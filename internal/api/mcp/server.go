package mcp

import (
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/NYTimes/gziphandler"
	sdkjsonrpc "github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/time/rate"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/benebsworth/paprika/internal/api/auth"
	insightsv1 "github.com/benebsworth/paprika/internal/api/paprika/insights/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/audit"
	"github.com/benebsworth/paprika/internal/cache"
	"github.com/benebsworth/paprika/internal/insights/checkwire"
	"github.com/benebsworth/paprika/internal/insights/guidance"
	paprikametrics "github.com/benebsworth/paprika/internal/metrics"
	"github.com/benebsworth/paprika/internal/version"
)

// codeScopeDenied is the JSON-RPC application error code returned for
// ErrScopeDenied. -32000..-32099 is the range the JSON-RPC spec reserves for
// implementation-defined server errors (distinct from -32700..-32600, which
// it reserves for its own predefined errors), so this is a legitimate,
// intentional use of that range rather than a code that risks colliding
// with a spec-defined one.
const codeScopeDenied int64 = -32001

// implementationName identifies this server during the MCP initialize
// handshake; the version comes from the ldflags-stamped build identity.
const (
	implementationName = "paprika"
)

// ServerConfig configures a Server. NewServer validates Registry,
// Authenticator, Cache, and Secret; the rest support the OAuth surface
// Task 14 adds via RegisterOAuthRoutes.
type ServerConfig struct {
	Registry      *Registry
	Authenticator auth.Authenticator
	Confirmer     *Confirmer
	Auditor       audit.Auditor
	Cache         *cache.Cache
	Secret        []byte // HMAC secret for minting access tokens
	PublicURL     string // external base URL, used in discovery metadata
	ClientID      string // statically registered OAuth client
	RedirectURIs  []string
	AccessTTL     time.Duration
	RefreshTTL    time.Duration
	// Identities holds the groups people last signed in with, which agent
	// access renews by. Surfaces with their own Cache should share one, so a
	// sign-in counts for all of them. Nil keeps them in Cache with
	// SignInMaxAge, which is then this surface's alone unless Cache is shared.
	Identities *IdentityStore
	// SignInMaxAge applies only when Identities is nil. Zero selects
	// DefaultSignInMaxAge.
	SignInMaxAge time.Duration
	// SignIns says whose agents may renew. Authenticator and
	// ConsoleAuthenticator check it for themselves. Nil lets everyone in.
	SignIns *auth.SignInList
	// AgentAuthorizer decides who may see and end other people's agents. Nil
	// means nobody; everyone can always manage their own.
	AgentAuthorizer auth.Authorizer
	// DynamicClientRegistry persists public registrations across component
	// replacement. Nil retains the in-memory local/test implementation.
	DynamicClientRegistry DynamicClientRegistry

	// AllowDynamicRegistrationOnly permits omitting both static ClientID and
	// RedirectURIs. It is an explicit opt-in for a DCR-only server; a partial
	// static pair is always rejected. Unregistered/empty client IDs remain
	// invalid, and dynamic clients still require consent and PKCE.
	AllowDynamicRegistrationOnly bool

	// RoutePrefix is the mount root of this server's OAuth surface: the
	// authorize/consent/token/register endpoints and well-known metadata all
	// live at RoutePrefix+"/…". Empty defaults to "/mcp". A second Paprika
	// component serving its own MCP surface (the observability gateway) mounts
	// at its own prefix — "/observe" — on the same public hostname, so OAuth
	// endpoints and discovery metadata never collide with the console's.
	RoutePrefix string

	// ProtocolPath is where the MCP protocol handler itself (what Handler()
	// serves) is mounted on the public hostname; it is the URL clients connect
	// to and the "resource" discovery metadata advertises. Empty defaults to
	// RoutePrefix: the console surface predates the split and serves the
	// protocol at its root (/mcp). The observability gateway sets
	// RoutePrefix="/observe" with ProtocolPath="/observe/mcp".
	ProtocolPath string

	// ConsentPath is where handleAuthorize redirects browsers to collect
	// explicit consent. Empty defaults to RoutePrefix+"/consent" (the console
	// UI serves that page for the default surface). A component mounting its
	// own prefix answers at this path and hands over to the same page.
	ConsentPath string

	// Audience is the token audience this server mints access tokens for and
	// its Authenticator must therefore verify. Empty defaults to
	// MCPTokenAudience. Distinct surfaces use distinct audiences so a token
	// minted for one can never be replayed against another that shares the
	// HMAC secret.
	Audience string

	// SupportedScopes is the set of scopes this authorization server grants
	// and advertises in discovery metadata. Empty defaults to read+write. The
	// observability gateway grants ScopeObserve, plus optional ScopeInsightsWrite.
	SupportedScopes []Scope

	// Signals optionally offers the observability gateway's tools on this
	// surface too, so that one connection covers both. Nil keeps them apart.
	// See SignalsConfig.
	Signals *SignalsConfig

	// DisableConsoleResources suppresses registration of the interactive
	// fleet-console resource and its companion tools (open_fleet,
	// search_mentions, application resource templates) — console affordances
	// that only make sense on the surface whose tools they invoke. Servers
	// that only serve non-console tools (the observability gateway) set this.
	DisableConsoleResources bool

	// RegisterResources optionally registers surface-specific MCP resources
	// (for example, Observe's ui://paprika/dashboard MCP App) on the SDK server.
	RegisterResources func(*sdkmcp.Server)

	// LinkRequestCancellation restores the HTTP carrier's cancellation and
	// deadline for tool handlers on legacy protocols too. The SDK propagates
	// those signals only for newer protocols. Enable this for the read-only
	// observability surface; other surfaces retain their existing behavior.
	LinkRequestCancellation bool

	// GzipLevel sets the compression level the protocol handler applies to
	// responses for clients that send Accept-Encoding: gzip. Zero selects
	// the gziphandler default (6). Surfaces that ship large, highly
	// repetitive JSON payloads to many concurrent clients (the observability
	// gateway's query tools) may trade a few percent of compression ratio
	// for a several-fold cut in flate CPU by setting 1-3.
	GzipLevel int

	// ConsoleAuthenticator authenticates the OAuth authorize/consent surface
	// (GET /mcp/authorize, POST /mcp/authorize/consent) as a console user —
	// the same Google OIDC + Paprika self-signed authenticator stack the
	// console API itself uses (auth.BuildAuthenticator), not an MCP-audience
	// access token. An MCP access token is only ever minted by /mcp/token,
	// which itself needs an authorization code from /mcp/authorize — using
	// the MCP-audience Authenticator here would make the flow circular and
	// impossible for any client to complete.
	//
	// When left nil, it defaults to Authenticator, purely for test
	// convenience (many existing tests construct a ServerConfig that never
	// exercises the authorize/consent surface at all). Production callers
	// (cmd/main.go's buildMCPHandlers) must always set this explicitly to
	// the real console authenticator stack, or the circular MCP-audience
	// requirement this field exists to break returns.
	ConsoleAuthenticator auth.Authenticator

	// Client is the Connect client tools/call dispatches through. Task 15's
	// buildMCPHandlers constructs it over NewInProcessTransport(connectHandler),
	// so a tool call re-enters the SAME otel -> auth -> audit -> service chain
	// that serves console requests — see the package doc on the blocker this
	// closes. A surface whose tools do not call the Connect API at all (the
	// observability gateway's tools close over their own connector backend)
	// leaves Client nil: the Invoker still dispatches, passing the nil client
	// through to Invoke funcs that ignore it. Client is deliberately not part
	// of NewServer's required-field validation: a server built without one
	// still serves tools/list and the unauthenticated-401 path; a tools/call
	// reaches the tool's Invoke with a nil client, which console tools would
	// dereference — which is exactly why no console tool is ever registered on
	// a no-client surface.
	Client v1connect.PaprikaServiceClient
}

// Server serves the MCP protocol: tool discovery and invocation over
// Streamable HTTP, authenticating every request with the same Authenticator
// the console API uses.
type Server struct {
	registry      *Registry
	authenticator auth.Authenticator
	invoker       *Invoker
	cache         *cache.Cache
	publicURL     string
	clientID      string
	redirectURIs  []string

	// dynClients holds OAuth clients created by POST /mcp/register (RFC 7591
	// dynamic registration). Real connectors (Claude, Codex) each register
	// their own client_id + redirect URIs at connect time; the static
	// clientID/redirectURIs pair remains for first-party clients.
	dynMu          sync.Mutex
	dynClients     map[string][]string
	dynClientNames map[string]string
	clientRegistry DynamicClientRegistry

	identities      *IdentityStore
	signIns         *auth.SignInList
	agentAuthorizer auth.Authorizer
	auditor         audit.Auditor

	secret     []byte
	accessTTL  time.Duration
	refreshTTL time.Duration
	streamable http.Handler
	gzipLevel  int

	// routePrefix, consentPath, audience and supportedScopes shape this
	// server's OAuth surface and discovery metadata — see ServerConfig. They
	// exist so a second component (the observability gateway) can serve its
	// own MCP endpoint from the same binary without colliding with the
	// console surface's routes, scopes, or token audience.
	routePrefix             string
	protocolPath            string
	consentPath             string
	audience                string
	supportedScopes         []Scope
	signals                 *signals
	disableConsoleResources bool
	registerResources       func(*sdkmcp.Server)
	linkRequestCancellation bool
	// keepCarrier keeps the HTTP request's own context at hand, for the tool
	// handlers that link to it.
	keepCarrier bool

	// authorizeAuthenticator authenticates GET /mcp/authorize and POST
	// /mcp/authorize/consent — see ServerConfig.ConsoleAuthenticator. The
	// /mcp protocol endpoint (serveHTTP) always uses authenticator, never
	// this field: they are deliberately two distinct authenticators for two
	// distinct surfaces.
	authorizeAuthenticator auth.Authenticator

	// rateLimit bounds /mcp protocol requests per authenticated subject.
	rateLimit *principalRateLimiter
	// Public registration has no authenticated subject. Use one fixed
	// server-lifetime bucket, without trusting caller-supplied IP headers.
	registrationLimit *rate.Limiter
	// credCache reuses short-lived internal console/signals JWTs for half their
	// TTL so burst tool calls avoid re-signing and hit downstream auth caches.
	credCache internalCredentialCache
}

// NewServer validates cfg and builds a Server. Registry, Authenticator,
// Cache, and Secret are required — a server missing its authenticator must
// not start.
//
//nolint:gocritic // cfg is ServerConfig by value per the spec's literal constructor signature (Task 15's buildMCPHandlers constructs one inline); switching to a pointer would change the public API.
func NewServer(cfg ServerConfig) (*Server, error) {
	if err := validateServerConfig(&cfg); err != nil {
		return nil, err
	}
	shape, err := resolveSurfaceShape(&cfg)
	if err != nil {
		return nil, err
	}

	consoleAuthenticator := cfg.ConsoleAuthenticator
	if consoleAuthenticator == nil {
		consoleAuthenticator = cfg.Authenticator
	}

	s := &Server{
		registry:                cfg.Registry,
		authenticator:           cfg.Authenticator,
		authorizeAuthenticator:  consoleAuthenticator,
		cache:                   cfg.Cache,
		publicURL:               cfg.PublicURL,
		clientID:                cfg.ClientID,
		redirectURIs:            cfg.RedirectURIs,
		dynClients:              map[string][]string{},
		dynClientNames:          map[string]string{},
		identities:              cfg.Identities,
		signIns:                 cfg.SignIns,
		agentAuthorizer:         cfg.AgentAuthorizer,
		auditor:                 cfg.Auditor,
		clientRegistry:          cfg.DynamicClientRegistry,
		secret:                  cfg.Secret,
		accessTTL:               defaultDuration(cfg.AccessTTL, defaultAccessTTL),
		refreshTTL:              defaultDuration(cfg.RefreshTTL, defaultRefreshTTL),
		rateLimit:               newPrincipalRateLimiter(),
		registrationLimit:       rate.NewLimiter(registrationRatePerSecond, registrationRateBurst),
		routePrefix:             shape.routePrefix,
		protocolPath:            shape.protocolPath,
		consentPath:             shape.consentPath,
		audience:                shape.audience,
		supportedScopes:         shape.supportedScopes,
		disableConsoleResources: cfg.DisableConsoleResources,
		registerResources:       cfg.RegisterResources,
		linkRequestCancellation: cfg.LinkRequestCancellation,
		keepCarrier:             cfg.LinkRequestCancellation || cfg.Signals != nil,
		gzipLevel:               cfg.GzipLevel,
	}
	if cfg.Signals != nil {
		if s.signals, err = newSignals(cfg.Signals); err != nil {
			return nil, err
		}
	}
	if s.identities == nil {
		s.identities = NewIdentityStore(cfg.Cache, cfg.SignInMaxAge)
	}
	if s.auditor == nil {
		s.auditor = audit.NoopAuditor{}
	}
	// The Invoker is built unconditionally: surfaces without a Connect client
	// (the observability gateway) still dispatch tools — their Invoke funcs
	// close over their own backend and never touch the client — and console
	// surfaces keep the identical single dispatch path.
	s.invoker = NewInvoker(cfg.Registry, cfg.Client, cfg.Confirmer, cfg.Auditor)
	s.streamable = newStreamableHandler(s, cfg.Registry)
	return s, nil
}

// validateServerConfig checks dependencies before constructing a serving
// instance. OAuth registration policy is validated separately from those
// dependencies so DCR-only operation remains an explicit, closed choice.
func validateServerConfig(cfg *ServerConfig) error {
	if cfg.Registry == nil {
		return errors.New("mcp: ServerConfig.Registry is required")
	}
	if cfg.Authenticator == nil {
		return errors.New("mcp: ServerConfig.Authenticator is required")
	}
	if cfg.Cache == nil {
		return errors.New("mcp: ServerConfig.Cache is required")
	}
	if len(cfg.Secret) == 0 {
		return errors.New("mcp: ServerConfig.Secret is required")
	}
	if cfg.AccessTTL < 0 || cfg.RefreshTTL < 0 || cfg.SignInMaxAge < 0 {
		return errors.New("mcp: token lifetimes cannot be negative")
	}
	if err := validatePublicURL(cfg.PublicURL); err != nil {
		return err
	}
	return validateOAuthClientConfig(cfg)
}

func validateOAuthClientConfig(cfg *ServerConfig) error {
	// Preserve the fleet's required static pair by default. A DCR-only
	// surface may explicitly omit both, without installing a placeholder
	// client or weakening the clientIDAllowed gate.
	if cfg.ClientID == "" && (len(cfg.RedirectURIs) > 0 || !cfg.AllowDynamicRegistrationOnly) {
		return errors.New("mcp: ServerConfig.ClientID is required")
	}
	if len(cfg.RedirectURIs) == 0 && (cfg.ClientID != "" || !cfg.AllowDynamicRegistrationOnly) {
		return errors.New("mcp: ServerConfig.RedirectURIs is required")
	}
	return nil
}

// surfaceShape is everything resolveSurfaceShape defaulted and validated
// about this server's public surface — mount prefixes, consent redirect,
// token audience, and the granted scope set — returned as one value so the
// constructor stays readable.
type surfaceShape struct {
	routePrefix     string
	consentPath     string
	protocolPath    string
	audience        string
	supportedScopes []Scope
}

// resolveSurfaceShape combines the mount-path and grant resolvers; every rule
// inside them fails construction loudly rather than letting a misconfigured
// surface start.
func resolveSurfaceShape(cfg *ServerConfig) (surfaceShape, error) {
	routePrefix, consentPath, protocolPath, err := resolveMountPaths(cfg)
	if err != nil {
		return surfaceShape{}, err
	}
	audience, supportedScopes, err := resolveGrants(cfg)
	if err != nil {
		return surfaceShape{}, err
	}
	return surfaceShape{
		routePrefix:     routePrefix,
		consentPath:     consentPath,
		protocolPath:    protocolPath,
		audience:        audience,
		supportedScopes: supportedScopes,
	}, nil
}

// resolveMountPaths defaults and validates where this surface lives on the
// public hostname: the OAuth root, the consent redirect target, and the MCP
// protocol endpoint.
func resolveMountPaths(cfg *ServerConfig) (routePrefix, consentPath, protocolPath string, err error) {
	routePrefix, err = normalizeRoutePrefix(cfg.RoutePrefix)
	if err != nil {
		return "", "", "", err
	}
	consentPath = cfg.ConsentPath
	if consentPath == "" {
		consentPath = routePrefix + "/consent"
	}
	if !strings.HasPrefix(consentPath, "/") {
		return "", "", "", fmt.Errorf("mcp: ServerConfig.ConsentPath must start with /, got %q", consentPath)
	}
	protocolPath = cfg.ProtocolPath
	if protocolPath == "" {
		protocolPath = routePrefix
	}
	if !strings.HasPrefix(protocolPath, "/") || strings.HasSuffix(protocolPath, "/") {
		return "", "", "", fmt.Errorf("mcp: ServerConfig.ProtocolPath must start with / and not end with one, got %q", protocolPath)
	}
	return routePrefix, consentPath, protocolPath, nil
}

// resolveGrants defaults and validates what this surface may grant: the token
// audience minting uses and the supported (advertised, consent-enforced) scope
// set.
func resolveGrants(cfg *ServerConfig) (string, []Scope, error) {
	supportedScopes := cfg.SupportedScopes
	if len(supportedScopes) == 0 {
		supportedScopes = []Scope{ScopeRead, ScopeWrite}
	}
	for _, sc := range supportedScopes {
		if !isKnownScope(sc) {
			return "", nil, fmt.Errorf("mcp: ServerConfig.SupportedScopes contains unknown scope %q", sc)
		}
	}
	if cfg.Signals != nil {
		supportedScopes = scopesWithSignals(supportedScopes, cfg.Signals)
	}
	audience := cfg.Audience
	if audience == "" {
		audience = MCPTokenAudience
	}
	return audience, supportedScopes, nil
}

// normalizeRoutePrefix applies the ServerConfig.RoutePrefix default and
// rejects shapes that would produce broken or ambiguous OAuth route mounts:
// the prefix must start with "/" (it is a path prefix, never a full URL) and
// must not end with one (every mount appends "/…" literally).
func normalizeRoutePrefix(prefix string) (string, error) {
	if prefix == "" {
		return defaultRoutePrefix, nil
	}
	if !strings.HasPrefix(prefix, "/") || strings.HasSuffix(prefix, "/") {
		return "", fmt.Errorf("mcp: ServerConfig.RoutePrefix must start with / and not end with one, got %q", prefix)
	}
	return prefix, nil
}

// validatePublicURL requires publicURL to be an absolute URL. It is embedded
// verbatim into the WWW-Authenticate challenge's resource_metadata parameter
// (writeUnauthenticated); RFC 9728 section 3.2 requires that to be an
// absolute URL, and an empty or relative PublicURL would silently produce a
// challenge no client can resolve.
func validatePublicURL(publicURL string) error {
	u, err := url.Parse(publicURL)
	if err != nil {
		return fmt.Errorf("mcp: ServerConfig.PublicURL: %w", err)
	}
	if !u.IsAbs() {
		return fmt.Errorf("mcp: ServerConfig.PublicURL must be an absolute URL, got %q", publicURL)
	}
	return nil
}

// newStreamableHandler builds the SDK's Streamable HTTP handler around a
// server carrying every tool in r, in Stateless+JSONResponse mode: each
// request is served against a fresh, default-initialized session and the
// response body is plain JSON rather than an SSE stream. That combination
// matches this package's request/response tool-call model and lets a caller
// invoke a tool without first running the initialize handshake.
func newStreamableHandler(s *Server, r *Registry) *sdkmcp.StreamableHTTPHandler {
	description, instructions := serverDescriptionAndInstructions(s.disableConsoleResources, s.supportedScopes)
	sdkSrv := sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:        implementationName,
		Title:       "Paprika",
		Description: description,
		Version:     version.Version,
		WebsiteURL:  s.publicURL,
		Icons:       paprikaIcons(),
	}, &sdkmcp.ServerOptions{
		Instructions: instructions,
		SetCacheable: func(_ context.Context, _ sdkmcp.Request, c *sdkmcp.Cacheable) {
			// All protocol requests are authenticated. Never let a host cache
			// project-scoped resource contents across authenticated subjects.
			c.CacheScope = "private"
			c.TTLMs = 0
		},
	})

	tools := r.All()
	for i := range tools {
		tool := &tools[i]
		destructive := tool.Destructive
		title := tool.Title
		if title == "" {
			title = strings.ReplaceAll(tool.Name, "_", " ")
			title = strings.ToUpper(title[:1]) + title[1:]
		}
		var outputSchema any
		if len(tool.OutputSchema) > 0 {
			outputSchema = tool.OutputSchema
		}
		sdkSrv.AddTool(&sdkmcp.Tool{
			Name:         tool.Name,
			Title:        title,
			Description:  tool.Description,
			InputSchema:  tool.InputSchema,
			OutputSchema: outputSchema,
			Meta:         s.toolAuthMeta(tool),
			Icons:        tool.Icons,
			Annotations: &sdkmcp.ToolAnnotations{
				ReadOnlyHint:    tool.Scope == ScopeRead || tool.Scope == ScopeObserve,
				IdempotentHint:  tool.Scope == ScopeRead || tool.Scope == ScopeObserve,
				DestructiveHint: &destructive,
			},
		}, s.callTool)
	}
	if !s.disableConsoleResources {
		s.registerAppResources(sdkSrv)
	}
	if s.registerResources != nil {
		s.registerResources(sdkSrv)
	}
	if s.signals != nil {
		sdkSrv.AddReceivingMiddleware(s.withSignals)
	}

	return sdkmcp.NewStreamableHTTPHandler(
		func(*http.Request) *sdkmcp.Server { return sdkSrv },
		&sdkmcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, PropagateRequestCancellation: true},
	)
}

// toolAuthMeta explicitly advertises the OAuth scope each tool requires.
// ChatGPT uses the securitySchemes descriptor alongside OAuth resource
// discovery to decide when to show a Connect or reauthorization prompt.
// Retain existing MCP App metadata instead of replacing it.
func (s *Server) toolAuthMeta(tool *Tool) sdkmcp.Meta {
	meta := make(sdkmcp.Meta, len(tool.Meta)+1)
	for key, value := range tool.Meta {
		meta[key] = value
	}
	scopes := []string{string(tool.Scope)}
	// The Observe gateway requires observe read access to reach its tools.
	// Authoring adds a separate permission, not a replacement for read access.
	if s.disableConsoleResources && tool.Scope == ScopeInsightsWrite {
		scopes = []string{string(ScopeObserve), string(ScopeInsightsWrite)}
	}
	meta["securitySchemes"] = []map[string]any{{
		"type":   "oauth2",
		"scopes": scopes,
	}}
	return meta
}

// observeAuthoringInstructions orders the observe rules by importance. Claude
// Code keeps only the first 4096 characters of MCP server instructions, so scope
// and safety come first, then the dashboard workflow, then a compact composition
// summary. The full composition rules are in the get_insights_schema notes, which
// have no length limit. TestServedInstructionsFitClaudeCodeLimit enforces the bound.
// Clients such as ChatGPT receive no skill text, so the dashboard rules travel in
// this initialize response.
func observeAuthoringInstructions() string {
	return strings.Join(append(observeQueryInstructions(),
		"Workflow: "+strings.Join(guidance.MCPDashboardWorkflow(), " "),
		"Composition: "+strings.Join(guidance.MCPDashboardComposition(), " ")+" Before authoring, call get_insights_schema (dashboard, widget, plugin, saved_query), list_starters/get_starter and list_insights_providers.",
	), " ")
}

func observeQueryInstructions() []string {
	return []string{
		"Prefer query_dashboard when a dashboard covers the question: list_application_dashboards or list_dashboards finds its ID; a variables map and optional range set filters. One call collects all widget signals and runs identical queries once. Read structuredContent for exact values, states and ETags. Needs paprika:observe, not authoring consent.",
		"Preserve errors, unavailable signals and truncation; empty results do not establish health. For standalone queries, discover authorized providers, metric names, labels and trace services; use namespace/name, short range and small limit.",
		"Writes need paprika:insights:write and Insights write permission. Read current docs first (get_dashboard/get_saved_query), then create with a new ID or patch_saved_query/patch_dashboard (widget_edits + exact ETag). Revisions: list/get/restore_dashboard_revision. As-code: convert/plan/apply/release_dashboard.",
	}
}

func serverDescriptionAndInstructions(disableConsoleResources bool, supportedScopes []Scope) (description, instructions string) {
	description = "Application delivery, fleet health, drift, and deployment diagnostics."
	instructions = "Use open_fleet for the interactive fleet console and get_application_health for a bounded application health report. Diagnose before taking actions; preserve explicit unknown and unavailable evidence. Writes require paprika:write and destructive actions use the existing confirmation flow."
	if disableConsoleResources {
		description = "Read-only discovery and bounded queries for observability providers, logs, metrics, and traces."
		instructions = "Discover authorized providers and their signal capabilities before querying. Use an explicit provider namespace and name, a short time range, and a small result limit. Discover metric names, labels, and trace services before constructing queries. Preserve provider errors, unavailable signals, and truncation; empty results do not establish health. This surface requires paprika:observe and has no fleet delivery tools."
		if slices.Contains(supportedScopes, ScopeInsightsWrite) {
			description = "Observability discovery, compact dashboard query bundles, and authorized saved-query and dashboard authoring."
			instructions = observeAuthoringInstructions()
		}
	}
	return description, instructions
}

// Handler returns the http.Handler that serves the MCP protocol. It
// authenticates every request with the configured Authenticator before
// delegating to the underlying Streamable HTTP handler, so an unauthenticated
// request never reaches tool dispatch.
func (s *Server) Handler() http.Handler {
	// Tool results carry the payload twice on the wire (structuredContent and
	// a serialized TextContent fallback); gzip collapses the duplication for
	// clients that send Accept-Encoding. Stateless+JSONResponse mode means no
	// SSE streams flow through here, so buffering is safe. Surfaces with a
	// configured GzipLevel (the observability gateway) trade a little ratio
	// for a large flate-CPU cut; everyone else keeps the gziphandler default.
	inner := http.HandlerFunc(s.serveHTTP)
	if s.gzipLevel >= gzip.BestSpeed && s.gzipLevel <= gzip.BestCompression {
		return gziphandler.MustNewGzipLevelHandler(s.gzipLevel)(inner)
	}
	return gziphandler.GzipHandler(inner)
}

// LimitPrincipal applies the same per-subject rate limit as /mcp to next. The
// request's principal must already be on its context (the caller's observe
// scope middleware sets it), so REST routes and /mcp draw on one bucket per
// subject. A request with no principal is refused, never passed unlimited.
func (s *Server) LimitPrincipal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal := auth.PrincipalFromContext(r.Context())
		if principal == nil {
			http.Error(w, "unauthenticated", http.StatusUnauthorized)
			return
		}
		if err := s.rateLimit.Wait(r.Context(), principal.Subject); err != nil {
			if errors.Is(err, errRateQueueCapacity) {
				w.Header().Set("Retry-After", strconv.Itoa(rateRetryAfterSeconds(err)))
				w.Header().Set(LimitScopeHeader, ScopePrincipal)
				http.Error(w, "rate limit queue is full; retry shortly", http.StatusTooManyRequests)
				return
			}
			http.Error(w, "request canceled while queued", http.StatusRequestTimeout)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// consoleCredentialTTL bounds the lifetime of the internal credential
// mintConsoleCredential mints for each authenticated MCP request. It never
// leaves this process — NewInProcessTransport's RoundTrip hands it straight
// to an in-memory http.Handler, no socket involved — so it only needs to
// outlive one synchronous in-process Connect call, not survive any kind of
// transit or storage. Seconds, not hours: 30s comfortably covers even a slow
// downstream call (a Kubernetes read, a git-backed render) while keeping the
// window in which this credential would still verify as short as a TTL can
// practically make it, in case anything downstream logs or otherwise
// captures it.
const consoleCredentialTTL = 30 * time.Second

// mintConsoleCredential mints a short-lived, unscoped self-signed token for
// the in-process Connect request tools/call issues, carrying p's real
// subject/email/name and exact groups so the audit trail records the acting
// user rather than a service identity. Its audience is auth.ConsoleAPIAudience,
// distinct from this server's own MCP-audience tokens (MCPTokenAudience) —
// see transport.go's internalCredentialKey doc comment for why forwarding
// the caller's own MCP-audience token instead would defeat the console
// chain's audience check entirely.
//
// It deliberately carries no "scope" claim. Scope enforcement for MCP tool
// calls lives entirely in the Invoker (invoke.go), upstream of this call and
// upstream of every use of the credential this mints; the console Connect
// chain has no scope concept of its own, and stamping one onto this
// credential could be mistaken for a grant it does not carry.
func (s *Server) mintConsoleCredential(p *auth.Principal) (string, error) {
	key := hashInternalCredentialKey(s.secret, auth.ConsoleAPIAudience, "", "", p)
	return s.credCache.getOrMint(key, func() (string, error) {
		token, err := auth.IssueTokenWithOptions(auth.TokenOptions{
			Subject:       p.Subject,
			Email:         p.Email,
			EmailVerified: p.EmailVerified,
			Name:          p.Name,
			Groups:        append([]string{}, p.Groups...),
			Agent:         cmp.Or(p.Agent, unnamedAgent),
			Audience:      auth.ConsoleAPIAudience,
			TTL:           consoleCredentialTTL,
			Secret:        s.secret,
		})
		if err != nil {
			return "", fmt.Errorf("mcp: mint internal console credential: %w", err)
		}
		return token, nil
	})
}

// serveHTTP authenticates r, attaches the resulting Principal and a freshly
// minted internal credential to its context, and delegates to the
// Streamable HTTP handler.
//
// The internal credential is what closes the blocker this task exists for:
// nothing else attaches credentials to the in-process Connect request
// tools/call eventually issues, so without it every tool call would fail
// CodeUnauthenticated against a production chain that always has auth
// enabled. Stashing it here — once, right after authenticating the caller
// ourselves and minting a credential for the SAME identity but the
// console API's own audience — lets NewInProcessTransport's RoundTrip
// (transport.go) forward it as the outgoing request's Authorization header,
// so the SAME Connect auth interceptor that guards console requests
// validates it again and derives the Principal the Authorizer enforces
// project scoping against. See ConfirmationRequiredError and the
// package-level blocker note for the rest of the flow.
func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	// Native MCP clients omit Origin. Browser requests must come from the
	// configured deployment origin, never a caller-controlled Host header.
	if !s.validOrigin(r.Header.Values("Origin")) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	ctx := auth.WithRequest(r.Context(), r)
	principal, err := s.authenticator.Authenticate(ctx)
	if err != nil {
		if errors.Is(err, auth.ErrUnauthenticated) {
			s.writeUnauthenticated(w)
			return
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	ctx = auth.WithPrincipal(ctx, principal)

	// Allow a brief, bounded queue wait for bursts. Every waiting request
	// retains its caller's cancellation; no work runs after disconnect.
	if err := s.rateLimit.Wait(ctx, principal.Subject); err != nil {
		if errors.Is(err, errRateQueueCapacity) {
			w.Header().Set("Retry-After", strconv.Itoa(rateRetryAfterSeconds(err)))
			w.Header().Set(LimitScopeHeader, ScopePrincipal)
			http.Error(w, "rate limit queue is full; retry shortly", http.StatusTooManyRequests)
			return
		}
		http.Error(w, "request canceled while queued", http.StatusRequestTimeout)
		return
	}

	// The console credential exists solely for the in-process Connect hop
	// tools/call issues through NewInProcessTransport, so it is minted only
	// when a Connect client is configured. The principal-bearing context is
	// attached unconditionally: scope gates in resource and tool handlers read
	// the principal from it regardless of whether a Connect client exists.
	r = r.WithContext(ctx)
	if s.invoker != nil && s.invoker.client != nil {
		credential, err := s.mintConsoleCredential(principal)
		if err != nil {
			log.FromContext(ctx).Error(err, "mcp: mint internal console credential failed")
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		ctx = withInternalCredential(ctx, credential)
		r = r.WithContext(ctx)
	}
	// Bound the JSON-RPC body — tool args are small JSON payloads and no
	// legitimate call needs more than a megabyte; an unbounded body is a
	// memory-DoS vector on an authenticated-but-untrusted surface.
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	r = ensureStreamableAccept(r)
	if s.keepCarrier {
		// Legacy SDK contexts detach Done and Deadline, but retain values. Keep
		// the authenticated carrier available without replacing the SDK context
		// (which also carries protocol cancellation and request identity).
		carrier := r.Context()
		ctx = context.WithValue(ctx, protocolRequestContextKey{}, carrier)
		r = r.WithContext(ctx)
	}
	s.streamable.ServeHTTP(w, r)
}

type protocolRequestContextKey struct{}

// linkProtocolRequestContext keeps SDK values and cancellation while restoring
// the carrier's earlier deadline and disconnect signal. Each tool invocation
// removes its callback and timer on completion, including error paths.
func linkProtocolRequestContext(ctx context.Context) (toolContext context.Context, cleanup func()) {
	carrier, ok := ctx.Value(protocolRequestContextKey{}).(context.Context)
	if !ok {
		return ctx, func() {}
	}
	linked, cancel := context.WithCancel(ctx)
	deadline, hasDeadline := carrier.Deadline()
	cancelDeadline := func() {}
	if hasDeadline {
		linked, cancelDeadline = context.WithDeadline(linked, deadline)
	}
	forwardCancellation := func() {
		if hasDeadline && carrier.Err() == context.DeadlineExceeded {
			// The copied deadline cancels the tool context with DeadlineExceeded.
			// Calling cancel here could race that timer and report Canceled instead.
			return
		}
		cancel()
	}
	stop := context.AfterFunc(carrier, forwardCancellation)
	if carrier.Err() != nil {
		forwardCancellation()
	}
	return linked, func() {
		stop()
		cancelDeadline()
		cancel()
	}
}

func (s *Server) validOrigin(origins []string) bool {
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	origin, err := url.Parse(origins[0])
	if err != nil || origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
		return false
	}
	public, err := url.Parse(s.publicURL)
	return err == nil && strings.EqualFold(origin.Scheme, public.Scheme) && strings.EqualFold(origin.Host, public.Host)
}

// ensureStreamableAccept widens r's Accept header, if needed, to what the
// SDK's Streamable HTTP handler requires on every request regardless of
// StreamableHTTPOptions.JSONResponse: both "application/json" and
// "text/event-stream". This server always runs in JSONResponse mode, so it
// never actually sends an event-stream response — a plain JSON-RPC caller
// like a raw curl POST (or this package's own doJSONRPC test helper)
// shouldn't have to know that SSE is part of the wire contract just to ask
// for JSON. A client that already sent a satisfying Accept header is left
// untouched.
//
// When widening is needed, this returns a CLONE of r rather than mutating
// r.Header in place: r's Header map is shared with the *http.Request the
// caller (net/http) owns — r.WithContext does not copy it — so mutating it
// directly would be visible outside this handler and violate the
// http.Handler contract that a handler must not modify the request it was
// given.
func ensureStreamableAccept(r *http.Request) *http.Request {
	jsonOK, streamOK := acceptsStreamable(r.Header.Values("Accept"))
	if jsonOK && streamOK {
		return r
	}
	clone := r.Clone(r.Context())
	clone.Header.Set("Accept", "application/json, text/event-stream")
	return clone
}

// acceptsStreamable reports whether values already indicates the caller
// accepts "application/json" and/or "text/event-stream", mirroring the
// SDK's own streamableAccepts parsing (mcp/streamable.go) — comma-separated
// values, base media type only, "*/*" and the relevant "type/*" wildcards
// counting for both — but additionally honouring an explicit q=0, which
// RFC 9110 section 12.5.1 defines as the client explicitly refusing that
// media type. A naive substring match would treat
// "application/json;q=0" as acceptance; it is the opposite.
func acceptsStreamable(values []string) (jsonOK, streamOK bool) {
	for _, value := range values {
		for _, raw := range strings.Split(value, ",") {
			base, params, _ := strings.Cut(strings.TrimSpace(raw), ";")
			if isZeroQuality(params) {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(base)) {
			case "application/json", "application/*":
				jsonOK = true
			case "text/event-stream", "text/*":
				streamOK = true
			case "*/*":
				jsonOK, streamOK = true, true
			}
		}
	}
	return jsonOK, streamOK
}

// isZeroQuality reports whether params (the ";"-separated parameters
// following a media type in an Accept header) contains an explicit "q=0".
func isZeroQuality(params string) bool {
	for _, p := range strings.Split(params, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(p), "=")
		if ok && strings.EqualFold(strings.TrimSpace(name), "q") && strings.TrimSpace(value) == "0" {
			return true
		}
	}
	return false
}

// writeUnauthenticated writes the 401 response an MCP client needs to
// discover this server's authorization server and re-run OAuth: the
// WWW-Authenticate challenge points at protected-resource metadata rather
// than naming any credential, so nothing sensitive appears in it. The
// metadata URL carries this server's route prefix, so challenges issued by
// one surface (e.g. the observability gateway at /observe) lead a client to
// THAT surface's metadata even when several share a hostname.
func (s *Server) writeUnauthenticated(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate",
		fmt.Sprintf(`Bearer resource_metadata="%s%s/.well-known/oauth-protected-resource"`, s.publicURL, s.routePrefix))
	w.WriteHeader(http.StatusUnauthorized)
}

// mcpTracerName names the tracer for MCP tool-call spans.
const mcpTracerName = "paprika/mcp"

// callTool is the ToolHandler installed for every tool in the registry. It
// dispatches by name through Invoker.Call rather than closing over any one
// tool, so the mapping from name to behaviour has exactly one source of
// truth: the registry itself.
//
// Each call gets one span, parent of the Connect and backend work it causes.
// The SDK rejects unregistered names before this handler runs, so the tool
// name is bounded by the registry. Like the metrics, the span carries only
// the bounded outcome, never error text, which can name resources or carry
// provider data.
func (s *Server) callTool(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
	name := req.Params.Name
	ctx, span := otel.Tracer(mcpTracerName).Start(ctx, "tools/call "+name,
		trace.WithAttributes(
			attribute.String("mcp.method.name", "tools/call"),
			attribute.String("gen_ai.operation.name", "execute_tool"),
			attribute.String("gen_ai.tool.name", name),
		),
	)
	defer span.End()
	if s.linkRequestCancellation {
		var cleanup func()
		ctx, cleanup = linkProtocolRequestContext(ctx)
		defer cleanup()
	}
	start := time.Now()
	var result any
	var err error
	if s.linkRequestCancellation && ctx.Err() != nil {
		err = ctx.Err()
	} else {
		result, err = s.invoke(ctx, auth.PrincipalFromContext(ctx), name, req.Params.Arguments)
	}
	outcome := toolCallOutcome(result, err)
	attrs := metric.WithAttributes(
		attribute.String("tool", name),
		attribute.String("outcome", outcome),
	)
	paprikametrics.MCPToolCalls.Add(ctx, 1, attrs)
	paprikametrics.MCPToolDuration.Record(ctx, time.Since(start).Milliseconds(), attrs)
	span.SetAttributes(attribute.String("outcome", outcome))
	if outcome == "error" {
		span.SetStatus(codes.Error, outcome)
	}

	var res *sdkmcp.CallToolResult
	if err != nil {
		res, err = s.mapInvokeError(ctx, name, err)
	} else {
		res, err = toolResult(result)
	}
	if res != nil {
		if raw, ok := res.StructuredContent.(json.RawMessage); ok && len(raw) > 0 {
			paprikametrics.MCPToolResponseBytes.Record(ctx, int64(len(raw)),
				metric.WithAttributes(attribute.String("tool", name)))
			span.SetAttributes(attribute.Int("mcp.tool.response_bytes", len(raw)))
		}
	}
	return res, err
}

// toolCallOutcome classifies the operation independently of its wire form:
// a successful JSON-RPC exchange may still contain an MCP tool error.
func toolCallOutcome(result any, err error) string {
	if err == nil {
		if sdkResult, ok := result.(*sdkmcp.CallToolResult); ok && sdkResult != nil && sdkResult.IsError {
			return "error"
		}
		return "ok"
	}
	var confirmErr *ConfirmationRequiredError
	switch {
	case errors.As(err, &confirmErr):
		return "confirmation_required"
	case errors.Is(err, ErrScopeDenied):
		return "scope_denied"
	case errors.Is(err, ErrToolNotFound):
		return "not_found"
	default:
		return "error"
	}
}

// invoke feeds Invoker.Call the per-request connection info. (The invoker is
// constructed unconditionally in NewServer, so the nil guard below is a
// should-never-happen defense, not a reachable configuration.)
func (s *Server) invoke(ctx context.Context, p *auth.Principal, name string, args json.RawMessage) (any, error) {
	if s.invoker == nil {
		return nil, &sdkjsonrpc.Error{
			Code:    sdkjsonrpc.CodeInternalError,
			Message: "mcp: server has no Connect client configured",
		}
	}
	connection, err := s.connectionInfo(p)
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, connectionInfoKey{}, connection)
	return s.invoker.Call(ctx, p, name, args)
}

// mapInvokeError translates an error from Invoker.Call into what callTool
// should return. Order matches the brief exactly:
//
//   - *ConfirmationRequiredError becomes a SUCCESSFUL tool result carrying
//     the preview and token, not a protocol error — the model needs to see
//     it to act on it, which an error response would hide.
//   - ErrScopeDenied returns an MCP error result with an OAuth challenge on
//     Observe and the historical JSON-RPC error on the fleet surface.
//   - ErrToolNotFound becomes a standard JSON-RPC method-not-found error.
//     In practice the SDK's own dispatcher rejects an unregistered tool name
//     before callTool ever runs (every registered handler corresponds to a
//     tool the registry has), so this arm is defence in depth rather than a
//     path normal traffic reaches — see mapInvokeError's test for direct
//     coverage of it.
//   - Anything else becomes a JSON-RPC CodeInternalError with a fixed,
//     generic message — never the upstream error's own text, which can
//     name resources or details the caller has no business seeing (e.g. a
//     Connect error naming a namespace or resource the caller cannot list).
//     The real error is logged server-side instead of discarded.
func (s *Server) mapInvokeError(ctx context.Context, name string, err error) (*sdkmcp.CallToolResult, error) {
	var confirmErr *ConfirmationRequiredError
	if errors.As(err, &confirmErr) {
		return confirmationResult(confirmErr)
	}
	switch {
	case errors.Is(err, ErrScopeDenied):
		// Preserve the historical fleet MCP protocol error; Observe also
		// provides the per-tool OAuth challenge ChatGPT needs to reconnect.
		if s.disableConsoleResources {
			challenge := fmt.Sprintf(
				`Bearer resource_metadata="%s%s/.well-known/oauth-protected-resource", error="insufficient_scope", error_description="Reauthorize Paprika Observe to grant the required scope"`,
				s.publicURL, s.routePrefix,
			)
			return &sdkmcp.CallToolResult{
				Meta: sdkmcp.Meta{"mcp/www_authenticate": []string{challenge}},
				Content: []sdkmcp.Content{&sdkmcp.TextContent{
					Text: s.scopeDeniedMessage(name),
				}},
				IsError: true,
			}, nil
		}
		return nil, &sdkjsonrpc.Error{Code: codeScopeDenied, Message: s.scopeDeniedMessage(name)}
	case errors.Is(err, ErrToolNotFound):
		return nil, &sdkjsonrpc.Error{Code: sdkjsonrpc.CodeMethodNotFound, Message: err.Error()}
	}
	if r := toolErrorResult(err); r != nil {
		return r, nil
	}
	log.FromContext(ctx).Error(err, "mcp: tool call failed", "tool", name)
	return nil, &sdkjsonrpc.Error{Code: sdkjsonrpc.CodeInternalError, Message: "mcp: internal error"}
}

// toolErrorResult preserves human-readable domain errors for MCP clients and
// adds only a fixed machine code for data consumers. Operational errors carry
// fixed text too: upstream endpoints, credentials and diagnostics stay private.
// A failed dashboard call also lists its issues and any retry delay, all bounded
// and printed in the same wire form the HTTP API uses.
func toolErrorResult(err error) *sdkmcp.CallToolResult {
	ce := toolConnectError(err)
	if ce == nil {
		return nil
	}
	text, operational := operationalToolErrorText[ce.Code()]
	if toolActionableCode(ce.Code()) {
		// The headline can echo upstream text, so it is escaped like every other
		// producer string: a newline or a bidirectional override cannot reach the agent.
		text = ce.Error()
		if inner := ce.Unwrap(); inner != nil {
			text = inner.Error()
		}
		text = checkwire.Printable(text)
	} else if !operational {
		return nil
	}
	errorBody := map[string]any{"code": ce.Code().String()}
	lines := []string{text}
	report, retryAfter := connectErrorDetails(ce)
	if report != nil {
		list, listErr := newIssueList(report)
		if listErr == nil {
			lines = append(lines, list.lines...)
			errorBody["issues"] = list.structured
			errorBody["total"] = list.total
			errorBody["truncated"] = list.truncated
		}
	}
	if retryAfter > 0 {
		seconds := int64(retryAfter / time.Second)
		lines = append(lines, fmt.Sprintf("Retry after %d seconds.", seconds))
		errorBody["retryAfterSeconds"] = seconds
	}
	return &sdkmcp.CallToolResult{
		IsError:           true,
		StructuredContent: map[string]any{"error": errorBody},
		Content:           []sdkmcp.Content{&sdkmcp.TextContent{Text: strings.Join(lines, "\n")}},
	}
}

// connectErrorDetails reads the details an upstream attached to a Connect error:
// a dashboard CheckReport and a RetryInfo delay. Other details are ignored, so
// nothing else reaches the tool result.
func connectErrorDetails(ce *connect.Error) (*insightsv1.CheckReport, time.Duration) {
	var report *insightsv1.CheckReport
	var retryAfter time.Duration
	for _, detail := range ce.Details() {
		message, err := detail.Value()
		if err != nil {
			continue
		}
		switch value := message.(type) {
		case *insightsv1.CheckReport:
			if report == nil {
				report = value
			}
		case *errdetails.RetryInfo:
			retryAfter = value.GetRetryDelay().AsDuration()
		}
	}
	return report, retryAfter
}

// issueList is the agent-facing rendering of a CheckReport: text lines that
// name each issue's severity, widget and pointer, and the same issues as
// structured JSON. Producer text is bounded and printed with control characters
// escaped, so a submitted key cannot add lines or hide text.
type issueList struct {
	lines      []string
	structured []json.RawMessage
	total      uint32
	truncated  bool
}

func newIssueList(report *insightsv1.CheckReport) (issueList, error) {
	var shown []*insightsv1.CheckFinding
	for _, finding := range report.GetIssues() {
		if len(shown) == checkwire.MaxIssues {
			break
		}
		shown = append(shown, checkwire.Bound(finding))
	}
	total := max(report.GetTotal(), checkwire.Count(len(report.GetIssues())))
	list := issueList{total: total, truncated: total > checkwire.Count(len(shown))}
	list.lines = append(list.lines, fmt.Sprintf("Issues (%d of %d shown):", len(shown), total))
	sharedFixText, sharedOK := sharedFix(shown)
	printed := make(map[string]bool)
	for _, finding := range shown {
		list.lines = append(list.lines, issueLine(finding))
		raw, err := checkwire.Marshal(finding)
		if err != nil {
			return issueList{}, fmt.Errorf("mcp: marshal issue: %w", err)
		}
		list.structured = append(list.structured, raw)
		if sharedOK || finding.GetFix() == "" {
			continue
		}
		// A fix sits directly under the first issue that carries it, so it reads as
		// that issue's fix. A later issue with the same rule and fix adds nothing;
		// the same rule with a different fix still prints.
		key := finding.GetRuleId() + "\x00" + finding.GetFix()
		if printed[key] {
			continue
		}
		printed[key] = true
		list.lines = append(list.lines, fmt.Sprintf("  Fix (%s): %s", checkwire.Printable(finding.GetRuleId()), checkwire.Printable(finding.GetFix())))
	}
	if sharedOK {
		list.lines = append(list.lines, "Fix for all shown issues: "+checkwire.Printable(sharedFixText))
	}
	return list, nil
}

// issueLine renders one issue as "- error /widgets/0/layout (widget w): message".
// The severity word is prose, so it is lowercase; the wire form stays
// SEVERITY_ERROR.
func issueLine(finding *insightsv1.CheckFinding) string {
	location := checkwire.Printable(finding.GetPointer())
	if location == "" {
		location = "document"
	}
	line := fmt.Sprintf("- %s %s", severityWord(finding.GetSeverity()), location)
	if finding.GetWidgetId() != "" {
		line += fmt.Sprintf(" (widget %s)", checkwire.Printable(finding.GetWidgetId()))
	}
	return line + ": " + checkwire.Printable(finding.GetMessage())
}

func severityWord(severity insightsv1.Severity) string {
	switch severity {
	case insightsv1.Severity_SEVERITY_ERROR:
		return "error"
	case insightsv1.Severity_SEVERITY_WARNING:
		return "warning"
	case insightsv1.Severity_SEVERITY_INFO:
		return "info"
	case insightsv1.Severity_SEVERITY_UNSPECIFIED:
		return "issue"
	default:
		return "issue"
	}
}

// sharedFix returns the fix text when every shown issue repeats the same one.
func sharedFix(findings []*insightsv1.CheckFinding) (string, bool) {
	if len(findings) == 0 || findings[0].GetFix() == "" {
		return "", false
	}
	for _, finding := range findings[1:] {
		if finding.GetFix() != findings[0].GetFix() {
			return "", false
		}
	}
	return findings[0].GetFix(), true
}

func toolConnectError(err error) *connect.Error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, err)
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, err)
	default:
		return nil
	}
}

var operationalToolErrorText = map[connect.Code]string{
	connect.CodeResourceExhausted: "tool execution capacity is exhausted; retry later.",
	connect.CodeDeadlineExceeded:  "tool execution timed out",
	connect.CodeCanceled:          "tool execution was canceled",
	connect.CodeUnauthenticated:   "tool authentication is required",
}

// toolActionableCode reports whether a Connect error code carries a
// caller-facing fix (missing entity, bad input) rather than a server fault.
func toolActionableCode(c connect.Code) bool {
	_, ok := actionableCodes[c]
	return ok
}

var actionableCodes = map[connect.Code]struct{}{
	connect.CodeNotFound:           {},
	connect.CodeInvalidArgument:    {},
	connect.CodeAlreadyExists:      {},
	connect.CodeAborted:            {},
	connect.CodeFailedPrecondition: {},
	connect.CodePermissionDenied:   {},
}

// scopeDeniedMessage names the scope a tool requires, for the -32001 error
// mapInvokeError returns for ErrScopeDenied. ErrScopeDenied is a bare
// sentinel with no such detail of its own, so this looks the tool back up in
// the registry to find it. Falling back to the sentinel's own text if the
// lookup somehow misses keeps this total rather than panicking on a name
// Invoker.Call itself would already have rejected as ErrToolNotFound.
func (s *Server) scopeDeniedMessage(name string) string {
	tool, ok := s.registry.Lookup(name)
	if !ok {
		return ErrScopeDenied.Error()
	}
	return fmt.Sprintf("tool %q requires scope %q", name, tool.Scope)
}

// confirmationResult renders a ConfirmationRequiredError as a successful
// CallToolResult: human-readable preview as text content, and the token the
// model must echo back via confirmation_token as structured content.
func confirmationResult(e *ConfirmationRequiredError) (*sdkmcp.CallToolResult, error) {
	structured := struct {
		Tool string `json:"tool"`
		// confirmation_token deliberately stays snake_case: it must match
		// the wire name the write tools' InputSchema declares (see
		// confirmationTokenProperty in tools_write.go), which the model
		// echoes back verbatim to execute the confirmed call.
		ConfirmationToken string `json:"confirmation_token"` //nolint:tagliatelle // must match the tool InputSchema's wire field name
	}{Tool: e.Tool, ConfirmationToken: e.Token}

	data, err := json.Marshal(structured)
	if err != nil {
		return nil, fmt.Errorf("mcp: marshal confirmation result: %w", err)
	}
	return &sdkmcp.CallToolResult{
		Content:           []sdkmcp.Content{&sdkmcp.TextContent{Text: e.Preview}},
		StructuredContent: json.RawMessage(data),
	}, nil
}

// toolResult renders a successful tool return value as a CallToolResult.
// Tool Invoke funcs typically return a Connect response's Msg — a proto.Message
// — so proto values are marshalled with protojson to get the field names and
// conventions an MCP client actually expects (snake_case JSON names,
// well-known-type handling); anything else falls back to encoding/json.
func toolResult(v any) (*sdkmcp.CallToolResult, error) {
	if result, ok := v.(*sdkmcp.CallToolResult); ok {
		return result, nil
	}
	data, err := marshalToolResult(v)
	if err != nil {
		return nil, err
	}
	return &sdkmcp.CallToolResult{
		Content:           []sdkmcp.Content{&sdkmcp.TextContent{Text: string(data)}},
		StructuredContent: json.RawMessage(data),
	}, nil
}

// CheckedResult renders a successful dashboard write or check. structuredContent
// is the payload with a checks member holding the report, and content[0] is that
// same JSON, as the MCP spec expects, so a client that drops structuredContent
// can still parse content[0]. content[1] is the checks verdict and the bounded
// issue list as text. A nil payload makes the checks object the whole result
// (validate_dashboard). A nil report on a write leaves the payload as toolResult
// renders it, for a service that does not send checks.
func CheckedResult(payload any, report *insightsv1.CheckReport) (*sdkmcp.CallToolResult, error) {
	if report == nil && payload != nil {
		return toolResult(payload)
	}
	if report == nil {
		report = &insightsv1.CheckReport{}
	}
	section, structured, err := renderCheckSection(report)
	if err != nil {
		return nil, err
	}
	if payload == nil {
		return checksOnlyResult(section, structured)
	}
	return checkedWriteResult(payload, section, structured)
}

// checksOnlyResult is the validate_dashboard result: the report as structured
// content and as its JSON text, then the verdict and issue lines.
func checksOnlyResult(section string, structured map[string]any) (*sdkmcp.CallToolResult, error) {
	data, err := json.Marshal(structured)
	if err != nil {
		return nil, fmt.Errorf("mcp: marshal checks: %w", err)
	}
	return checkedContent(data, section), nil
}

// checkedWriteResult is a successful write: the payload object with a checks
// member, as structured content and as its JSON text, then the verdict and
// issue lines. checks sits beside the document and never inside it.
func checkedWriteResult(payload any, section string, structured map[string]any) (*sdkmcp.CallToolResult, error) {
	data, err := marshalToolResult(payload)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return nil, errors.New("mcp: checked result payload must be a JSON object")
	}
	checks, err := json.Marshal(structured)
	if err != nil {
		return nil, fmt.Errorf("mcp: marshal checks: %w", err)
	}
	fields["checks"] = checks
	withChecks, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("mcp: marshal checked result: %w", err)
	}
	return checkedContent(withChecks, section), nil
}

// checkedContent pairs the structured JSON, repeated as the first text block,
// with the checks section as the second.
func checkedContent(structuredJSON []byte, section string) *sdkmcp.CallToolResult {
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: string(structuredJSON)},
			&sdkmcp.TextContent{Text: section},
		},
		StructuredContent: json.RawMessage(structuredJSON),
	}
}

// renderCheckSection is the agent-facing checks section: a verdict line, then
// the same bounded, escaped issue list a failed save renders. The verdict counts
// come from the report's severity counts, which cover findings past the cap.
func renderCheckSection(report *insightsv1.CheckReport) (section string, structured map[string]any, err error) {
	list, err := newIssueList(report)
	if err != nil {
		return "", nil, err
	}
	errorsCount, warnings, infos := report.GetErrorCount(), report.GetWarningCount(), report.GetInfoCount()
	verdict := fmt.Sprintf("Checks: %s, %s", countWord(errorsCount, "error"), countWord(warnings, "warning"))
	if errorsCount == 0 && warnings == 0 {
		verdict = "Checks passed"
	}
	if infos > 0 {
		verdict += " (" + countWord(infos, "info note") + ")"
	}
	lines := []string{verdict}
	if len(list.structured) > 0 {
		lines = append(lines, list.lines...)
	}
	issues := list.structured
	if issues == nil {
		issues = []json.RawMessage{}
	}
	structured = map[string]any{
		"errorCount":   errorsCount,
		"warningCount": warnings,
		"infoCount":    infos,
		"total":        list.total,
		"truncated":    list.truncated,
		"issues":       issues,
	}
	return strings.Join(lines, "\n"), structured, nil
}

// countWord writes a count with its word, pluralised for anything but one.
func countWord(n uint32, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// PreviewToolResult is toolResult for tools whose payload can be large (the
// observability gateway's query tools): structuredContent carries the full
// value verbatim, while the TextContent fallback renders at most maxTextBytes
// of the serialized JSON followed by a truncation marker pointing at
// structuredContent. Carrying multi-hundred-KB backend responses twice on
// the wire — once as text, once as structured content — doubles both
// bandwidth and the flate CPU the compression layer spends on a payload an
// LLM text consumer cannot usefully read whole anyway.
func PreviewToolResult(v any, maxTextBytes int) (*sdkmcp.CallToolResult, error) {
	data, err := marshalToolResult(v)
	if err != nil {
		return nil, err
	}
	var text string
	if truncated := len(data) - maxTextBytes; truncated > 0 {
		var sb strings.Builder
		sb.Grow(maxTextBytes + 80)
		sb.Write(data[:maxTextBytes])
		fmt.Fprintf(&sb, " … truncated %d bytes; the full payload is in structuredContent", truncated)
		text = sb.String()
	} else {
		text = string(data)
	}
	return &sdkmcp.CallToolResult{
		Content:           []sdkmcp.Content{&sdkmcp.TextContent{Text: text}},
		StructuredContent: json.RawMessage(data),
	}, nil
}

func marshalToolResult(v any) ([]byte, error) {
	if msg, ok := v.(proto.Message); ok {
		data, err := protojson.Marshal(msg)
		if err != nil {
			return nil, fmt.Errorf("mcp: protojson marshal: %w", err)
		}
		return data, nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("mcp: json marshal: %w", err)
	}
	return data, nil
}

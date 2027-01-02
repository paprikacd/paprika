package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"connectrpc.com/connect"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/metrics"
)

// DefaultProjectName is the project requests resolve to when a
// project-aware RPC leaves its project field empty — handlers and the
// authorization interceptor must agree on it or empty project becomes an
// authorization bypass.
const DefaultProjectName = "default"

// Config combines authentication and authorization configuration.
type Config struct {
	Enabled     bool
	BasicAuth   *BasicAuthConfig
	OIDC        *OIDCConfig
	TokenSecret []byte
	RBACRules   []RBACRule
	// Roles says how far roles decide access. Nil means ModeLegacy.
	Roles *RoleConfig
}

// SignIns says who may use this install at all.
func (c *Config) SignIns() *SignInList {
	if c.Roles == nil {
		return nil
	}
	return c.Roles.SignIns
}

// RoleConfig is the auth.authorization settings.
type RoleConfig struct {
	// Mode is empty for ModeLegacy.
	Mode Mode
	// Owners are subjects who are admins of the whole install in the role
	// model. They come from the server's own settings, never from the cluster.
	Owners []string
	// AgentRole is the most an agent may do, whoever it acts for. Empty means
	// DefaultAgentRole.
	AgentRole Role
	// Refused, when set, is told of every call the interceptor refuses. The
	// context carries the principal.
	Refused func(ctx context.Context, req connect.AnyRequest, err error)
	// Refusals is what ModeReport logs through. BuildAuthorizer makes one when
	// it is nil; share one so that a refusal is logged once per process.
	Refusals *RefusalReport
	// SignIns is auth.allowedSubjects with Owners. Nil lets in everyone the
	// sign-in provider does.
	SignIns *SignInList
}

// Interceptor builds the connect.Interceptor that enforces auth config.
//
// Unary RPCs are authenticated and, unless handlerAuthorizesProject lists
// them, authorized from their request message. A server-streaming RPC is
// authenticated from its request headers before connect reads the request
// body, so a request without valid credentials is answered before its body is
// read and never reaches the handler. Its handler authorizes the request itself,
// so only the procedures in handlerAuthorizedStreams may reach a handler; every
// other streaming procedure is denied. Client streams and bidirectional streams
// are denied for the same reason. With auth disabled, every RPC passes through.
func Interceptor(ctx context.Context, cfg Config, reader client.Reader) (connect.Interceptor, error) {
	if !cfg.Enabled {
		return connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
			return next
		}), nil
	}

	authn, authz, err := buildAuthnAuthz(ctx, cfg, reader)
	if err != nil {
		return nil, err
	}

	interceptor := &authInterceptor{authn: authn, authz: authz}
	if cfg.Roles != nil {
		interceptor.refused = cfg.Roles.Refused
	}
	return interceptor, nil
}

// authInterceptor enforces authentication and authorization on connect RPCs.
type authInterceptor struct {
	authn   Authenticator
	authz   Authorizer
	refused func(ctx context.Context, req connect.AnyRequest, err error)
}

var (
	authzAllowOpt         = metric.WithAttributes(attribute.String("decision", "allow"))
	authFailureUnknownOpt = metric.WithAttributes(attribute.String("method", "unknown"))
)

// WrapUnary authenticates, then authorizes, a unary request.
func (a *authInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		httpReq := requestFromSpec(req)
		if httpReq != nil {
			ctx = context.WithValue(ctx, requestContextKey{}, httpReq)
		}

		proc := req.Spec().Procedure

		principal, err := a.authenticate(ctx)
		if err != nil {
			return nil, connect.NewError(connect.CodeUnauthenticated, err)
		}

		ctx = WithPrincipal(ctx, principal)
		required, declared := PermissionFor(proc)
		if !declared {
			return nil, connect.NewError(connect.CodePermissionDenied,
				fmt.Errorf("procedure %s declares no permission: %w", proc, ErrUnauthorized))
		}
		ctx = withPermission(ctx, required.Permission)
		if handlerAuthorizesProject(proc) {
			return a.explained(ctx, req, next)
		}

		action, resource := classify(proc)
		namespace := namespaceFromRequest(req)
		project, named := projectFromRequest(req)

		checkCtx := withFirstCheck(ctx, named)
		if onlyCheckedHere[proc] {
			checkCtx = ctx
		}
		if err = a.authz.Authorize(checkCtx, principal, action, resource, namespace, project); err != nil {
			metrics.AuthzDenials.Add(ctx, 1, metric.WithAttributes(
				attribute.String("action", string(action)),
				attribute.String("resource", string(resource)),
			))
			if a.refused != nil {
				a.refused(ctx, req, err)
			}
			return nil, explainRefusal(ctx, a.authz, connect.NewError(connect.CodePermissionDenied, err))
		}
		metrics.AuthzDecisions.Add(ctx, 1, authzAllowOpt)

		return a.explained(ctx, req, next)
	}
}

// explained calls the handler, and says why when it refuses because of roles.
func (a *authInterceptor) explained(ctx context.Context, req connect.AnyRequest, next connect.UnaryFunc) (connect.AnyResponse, error) {
	resp, err := next(ctx, req)
	return resp, explainRefusal(ctx, a.authz, err)
}

// WrapStreamingClient is a pass-through: this interceptor guards servers only.
func (a *authInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// WrapStreamingHandler authenticates a server stream from its request headers
// before next runs, so before connect reads the request body. A procedure
// outside handlerAuthorizedStreams is denied after authentication.
func (a *authInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		httpReq := requestFromStream(conn)
		if httpReq != nil {
			ctx = context.WithValue(ctx, requestContextKey{}, httpReq)
		}

		proc := conn.Spec().Procedure

		principal, err := a.authenticate(ctx)
		if err != nil {
			return connect.NewError(connect.CodeUnauthenticated, err)
		}
		ctx = WithPrincipal(ctx, principal)

		if !handlerAuthorizedStreams[proc] {
			action, resource := classify(proc)
			metrics.AuthzDenials.Add(ctx, 1, metric.WithAttributes(
				attribute.String("action", string(action)),
				attribute.String("resource", string(resource)),
			))
			return connect.NewError(connect.CodePermissionDenied,
				fmt.Errorf("streaming procedure %s is not authorized: %w", proc, ErrUnauthorized))
		}

		if required, ok := PermissionFor(proc); ok {
			ctx = withPermission(ctx, required.Permission)
		}

		// The handler re-runs this check on its own schedule while the stream
		// stays open. It uses the same headers, so the re-check sees the same
		// credentials this request presented.
		ctx = withStreamReauthenticator(ctx, func(ctx context.Context) (*Principal, error) {
			if httpReq == nil {
				return nil, ErrUnauthenticated
			}
			return a.authenticate(context.WithValue(ctx, requestContextKey{}, httpReq))
		})
		return explainRefusal(ctx, a.authz, next(ctx, conn))
	}
}

// handlerAuthorizedStreams lists the server-streaming procedures whose handler
// authorizes the request itself, with the same action ActionFor returns for the
// procedure. Add a procedure here only after its handler performs that check.
// TestStreamingProceduresAreListedOrDenied fails when a generated streaming
// procedure is missing from this list and is not denied.
var handlerAuthorizedStreams = map[string]bool{
	v1connect.PaprikaServiceStreamResourceLogsProcedure:   true,
	v1connect.PaprikaServiceStreamPipelineEventsProcedure: true,
	v1connect.PaprikaServiceStreamFleetEventsProcedure:    true,
	streamv1connect.StreamServiceWatchStreamProcedure:     true,
}

// authenticate runs the configured authenticators and records the same
// metrics for every caller. It returns the principal on success.
func (a *authInterceptor) authenticate(ctx context.Context) (*Principal, error) {
	principal, err := a.authn.Authenticate(ctx)
	if err != nil {
		metrics.AuthFailures.Add(ctx, 1, authFailureUnknownOpt)
		return nil, err //nolint:wrapcheck // the error already wraps ErrUnauthenticated, and unary replies keep its text
	}
	metrics.AuthAttempts.Add(ctx, 1, metric.WithAttributes(attribute.String("subject", principal.Subject)))
	return principal, nil
}

// streamReauthKey carries the re-authenticator for a server stream.
type streamReauthKey struct{}

// withStreamReauthenticator stores the function a streaming handler calls to
// authenticate the stream's original request again. Only the interceptor sets it.
func withStreamReauthenticator(ctx context.Context, fn func(context.Context) (*Principal, error)) context.Context {
	return context.WithValue(ctx, streamReauthKey{}, fn)
}

// StreamReauthenticatorFromContext returns the re-authenticator the interceptor
// stored for a server stream, or nil when the call did not come through the
// streaming interceptor (auth disabled, or a direct call in tests).
func StreamReauthenticatorFromContext(ctx context.Context) func(context.Context) (*Principal, error) {
	if fn, ok := ctx.Value(streamReauthKey{}).(func(context.Context) (*Principal, error)); ok {
		return fn
	}
	return nil
}

func handlerAuthorizesProject(procedure string) bool {
	switch procedure {
	case v1connect.PaprikaServiceListComputeProcedure,
		v1connect.PaprikaServiceListWorkloadsProcedure,
		v1connect.PaprikaServiceGetWorkloadProcedure,
		v1connect.PaprikaServiceCreateWorkloadProcedure,
		v1connect.PaprikaServiceCreateWorkloadRunProcedure,
		v1connect.PaprikaServiceTerminateWorkloadProcedure,
		v1connect.PaprikaServiceQueryApplicationsProcedure,
		v1connect.PaprikaServiceQueryFleetMapProcedure,
		v1connect.PaprikaServiceQueryFleetMatrixProcedure,
		v1connect.PaprikaServiceGetSystemStatusProcedure,
		v1connect.PaprikaServiceGetSystemHealthProcedure,
		// Someone without any role may ask too, and learns that they have none.
		v1connect.PaprikaServiceGetMyAccessProcedure,
		// Its handler asks for a role on the whole install, in every mode.
		v1connect.PaprikaServiceGetAccessReportProcedure:
		return true
	default:
		return false
	}
}

func buildAuthnAuthz(ctx context.Context, cfg Config, reader client.Reader) (Authenticator, Authorizer, error) {
	authn, err := BuildAuthenticator(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}

	authz, err := BuildAuthorizer(cfg, reader)
	if err != nil {
		return nil, nil, err
	}

	return authn, authz, nil
}

// BuildAuthenticator builds the authenticator stack Interceptor uses to
// authenticate console API calls: Basic auth, OIDC ID tokens, and Paprika
// self-signed tokens, tried in that order. It builds no Authorizer and does not
// wrap the result in a connect.Interceptor.
//
// It is exported so a caller that needs to authenticate a plain *http.Request as
// a console user, outside of a Connect RPC, can reuse this package's
// authenticator construction rather than duplicate it. The MCP OAuth
// authorize/consent surface (internal/api/mcp/oauth.go's handleAuthorize and
// handleAuthorizeConsent) is the first such caller. It must authenticate the
// human in the browser as a console user, accepting the same OIDC and
// self-signed credentials the console accepts, rather than requiring an
// MCP-scoped access token, which nothing but this same authorize flow could
// ever mint.
func BuildAuthenticator(ctx context.Context, cfg Config) (Authenticator, error) {
	authenticators := []Authenticator{}

	if cfg.BasicAuth != nil {
		basic, err := NewBasicAuthenticator(*cfg.BasicAuth)
		if err != nil {
			return nil, fmt.Errorf("basic auth: %w", err)
		}
		authenticators = append(authenticators, basic)
	}

	if cfg.OIDC != nil {
		oidcAuth, err := NewOIDCAuthenticator(ctx, cfg.OIDC)
		if err != nil {
			return nil, fmt.Errorf("oidc auth: %w", err)
		}
		authenticators = append(authenticators, oidcAuth.Only(cfg.SignIns()))
	}

	if len(cfg.TokenSecret) > 0 {
		// Strict audience match: a token minted for any OTHER audience (most
		// importantly the MCP server's own "paprika-mcp", see
		// mcp.MCPTokenAudience) must never authenticate here. Before this,
		// NewSelfSignedAuthenticator performed no audience check at all, so
		// a read-scoped MCP token could authenticate directly against this
		// console/CLI Connect API as a full principal — bypassing the MCP
		// layer's scope gate and two-phase confirmation entirely. See
		// ConsoleAPIAudience's doc comment for the full rationale.
		selfSigned, err := NewSelfSignedAuthenticatorForAudience(cfg.TokenSecret, ConsoleAPIAudience, "")
		if err != nil {
			return nil, fmt.Errorf("self-signed auth: %w", err)
		}
		authenticators = append(authenticators, selfSigned.Only(cfg.SignIns()))
	}

	if len(authenticators) == 0 {
		return nil, errors.New("auth enabled but no authenticators configured")
	}

	return NewMultiAuthenticator(authenticators...), nil
}

// BuildAuthorizer creates the composed authorizer from config and a Kubernetes reader.
func BuildAuthorizer(cfg Config, reader client.Reader) (Authorizer, error) {
	var projects *ProjectAuthorizer
	if reader != nil {
		projects = NewProjectAuthorizer(reader)
	}
	legacy := buildLegacyAuthorizer(&cfg, projects)

	roles := cfg.Roles
	if roles == nil {
		roles = &RoleConfig{}
	}
	if roles.Mode == "" || roles.Mode == ModeLegacy {
		return legacy, nil
	}
	if err := validateRoles(cfg.RBACRules, roles); err != nil {
		return nil, err
	}
	model := newRoleModel(cfg.RBACRules, roles.Owners, projects)
	if roles.AgentRole != "" {
		model.agentRole = roles.AgentRole
	}
	if roles.Mode == ModeEnforce {
		return &enforcingAuthorizer{model: model}, nil
	}
	report := roles.Refusals
	if report == nil {
		report = NewRefusalReport()
	}
	return &reportingAuthorizer{next: legacy, model: model, report: report}, nil
}

// buildLegacyAuthorizer combines auth.rbac actions with AppProject actions.
func buildLegacyAuthorizer(cfg *Config, projects *ProjectAuthorizer) Authorizer {
	var authorizers []Authorizer
	// An entry that only gives a role says nothing here. Counting it would turn
	// "no rules" into "rules that allow nobody".
	rules := make([]RBACRule, 0, len(cfg.RBACRules))
	for i := range cfg.RBACRules {
		if cfg.RBACRules[i].Role == "" || len(cfg.RBACRules[i].Actions) > 0 {
			rules = append(rules, cfg.RBACRules[i])
		}
	}
	if len(rules) > 0 {
		authorizers = append(authorizers, NewRBACAuthorizer(rules))
	}
	if projects != nil {
		authorizers = append(authorizers, projects)
	}
	if len(authorizers) == 0 {
		// This should never happen when auth is enabled — the caller should
		// have configured at least RBAC rules or a project-scoped authorizer.
		// Fall back to a DenyAll authorizer so that silence does not mean
		// "allow".
		return &DenyAllAuthorizer{}
	}
	return &multiAuthorizer{authorizers: authorizers}
}

type multiAuthorizer struct {
	authorizers []Authorizer
}

func (m *multiAuthorizer) Authorize(ctx context.Context, p *Principal, action Action, resource Resource, namespace, project string) error {
	for _, a := range m.authorizers {
		if err := a.Authorize(ctx, p, action, resource, namespace, project); err != nil {
			return fmt.Errorf("authorizer denied: %w", err)
		}
	}
	return nil
}

func (m *multiAuthorizer) AuthorizedProjects(
	ctx context.Context,
	p *Principal,
	action Action,
	resource Resource,
	candidates []ProjectRef,
) ([]ProjectRef, error) {
	authorized := dedupProjectRefs(candidates)
	for _, authorizer := range m.authorizers {
		if len(authorized) == 0 {
			return nil, nil
		}
		providerResult, err := authorizer.AuthorizedProjects(ctx, p, action, resource, authorized)
		if err != nil {
			return nil, fmt.Errorf("filter authorized projects: %w", err)
		}
		authorized = intersectUniqueProjectRefs(authorized, providerResult)
	}
	return authorized, nil
}

func dedupProjectRefs(input []ProjectRef) []ProjectRef {
	if len(input) == 0 {
		return nil
	}
	if len(input) == 1 {
		return []ProjectRef{input[0]}
	}
	if len(input) <= 8 {
		out := make([]ProjectRef, 0, len(input))
		for _, project := range input {
			if !slices.Contains(out, project) {
				out = append(out, project)
			}
		}
		return out
	}
	seen := make(map[ProjectRef]struct{}, len(input))
	out := make([]ProjectRef, 0, len(input))
	for _, project := range input {
		if _, duplicate := seen[project]; duplicate {
			continue
		}
		seen[project] = struct{}{}
		out = append(out, project)
	}
	return out
}

// intersectUniqueProjectRefs intersects an already-deduplicated slice with
// allowed, preserving input's order. When allowed is identical to input or an
// order-preserving subsequence of input (the common case for built-in
// authorizers), no hash map or copy is allocated.
func intersectUniqueProjectRefs(uniqueInput, allowed []ProjectRef) []ProjectRef {
	if len(uniqueInput) == 0 || len(allowed) == 0 {
		return nil
	}
	if slices.Equal(uniqueInput, allowed) {
		return uniqueInput
	}
	if isOrderedSubsequence(uniqueInput, allowed) {
		return allowed
	}
	allowedSet := make(map[ProjectRef]struct{}, len(allowed))
	for _, project := range allowed {
		allowedSet[project] = struct{}{}
	}
	intersection := make([]ProjectRef, 0, min(len(uniqueInput), len(allowed)))
	for _, project := range uniqueInput {
		if _, accepted := allowedSet[project]; accepted {
			intersection = append(intersection, project)
		}
	}
	return intersection
}

func isOrderedSubsequence(uniqueInput, candidate []ProjectRef) bool {
	if len(candidate) > len(uniqueInput) {
		return false
	}
	i := 0
	for _, target := range candidate {
		for i < len(uniqueInput) && uniqueInput[i] != target {
			i++
		}
		if i >= len(uniqueInput) {
			return false
		}
		i++
	}
	return true
}

// onlyCheckedHere lists the methods whose handler checks nothing more, though
// they return what belongs to a namespace or the install. Someone needs their
// permission for all of it, not for something in it.
var onlyCheckedHere = map[string]bool{
	v1connect.PaprikaServiceGetApplicationSetProcedure:       true,
	v1connect.PaprikaServiceListNotificationConfigsProcedure: true,
	v1connect.PaprikaServiceGetObservabilityUsageProcedure:   true,
	v1connect.PaprikaServiceResolveSourceProcedure:           true,
	v1connect.PaprikaServiceRenderProcedure:                  true,
}

// projectFromRequest returns the project a request is about, and whether the
// request itself names it.
func projectFromRequest(req connect.AnyRequest) (project string, named bool) {
	type projectGetter interface {
		GetProject() string
	}
	msg := req.Any()
	if g, ok := msg.(projectGetter); ok {
		// Project-aware RPCs default an empty project to the default
		// project — the handlers do the same, and without it a caller could
		// omit project to skip the AppProject check entirely (the authorizer
		// treats "" as "no project constraint").
		if p := g.GetProject(); p != "" {
			return p, true
		}
		return DefaultProjectName, false
	}
	return "", false
}

func requestFromSpec(req connect.AnyRequest) *httpRequest {
	return newHTTPRequest(req.Peer(), req.Header())
}

// requestFromStream is requestFromSpec for a server stream, which carries its
// request headers on the connection rather than on a request value.
func requestFromStream(conn connect.StreamingHandlerConn) *httpRequest {
	return newHTTPRequest(conn.Peer(), conn.RequestHeader())
}

// newHTTPRequest copies the request headers into the minimal request the
// authenticators read. It returns nil for a peer without a protocol.
func newHTTPRequest(peer connect.Peer, header http.Header) *httpRequest {
	if peer.Protocol == "" {
		return nil
	}

	// We cannot recover the original *http.Request from connect request.
	// This is a minimal wrapper for header extraction.
	hdr := make(http.Header)
	for key, vals := range header {
		for _, v := range vals {
			hdr.Add(key, v)
		}
	}

	return &httpRequest{headers: hdr}
}

type httpRequest struct {
	headers http.Header
}

func (r *httpRequest) Header() http.Header {
	return r.headers
}

// ActionFor returns the action and resource the unary classifier requires for a
// procedure. Streaming handlers use it so their own checks are at least as
// strict as the unary path.
func ActionFor(procedure string) (Action, Resource) {
	return classify(procedure)
}

// classify returns the action and resource auth.rbac rules and AppProject
// actions are matched against. The interceptor refuses a procedure without a
// declared permission before it gets here, so the last line only keeps a
// missing entry from reading as harmless.
func classify(procedure string) (Action, Resource) {
	if p, ok := PermissionFor(procedure); ok {
		return p.Action, p.Resource
	}
	return ActionWrite, ResourceApplications
}

func namespaceFromRequest(req connect.AnyRequest) string {
	// Resolve the owning object's namespace, not a subordinate resource's.
	msg := req.Any()
	if ns, ok := extractNamespace(msg); ok {
		return ns
	}
	return ""
}

func extractNamespace(msg interface{}) (string, bool) {
	if msg == nil {
		return "", false
	}
	// Common protobuf patterns for namespace.
	type namespaceGetter interface {
		GetNamespace() string
	}
	if g, ok := msg.(namespaceGetter); ok {
		return g.GetNamespace(), true
	}
	type applicationNamespaceGetter interface {
		GetApplicationNamespace() string
	}
	if g, ok := msg.(applicationNamespaceGetter); ok {
		return g.GetApplicationNamespace(), true
	}
	type pipelineNamespaceGetter interface {
		GetPipelineNamespace() string
	}
	if g, ok := msg.(pipelineNamespaceGetter); ok {
		return g.GetPipelineNamespace(), true
	}
	return "", false
}

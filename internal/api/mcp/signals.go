package mcp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	sdkjsonrpc "github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/benebsworth/paprika/internal/api/auth"
)

const (
	// signalsTimeout is longer than the gateway's own HTTP write timeout, so
	// the gateway's answer about a slow query wins over a cut connection here.
	signalsTimeout = 50 * time.Second
	// signalsMaxResponse bounds one answer. The gateway limits results itself;
	// this only keeps a broken one from filling this process.
	signalsMaxResponse = 32 << 20
)

// SignalsConfig lets agents that connect to the fleet's address also use the
// observability gateway's tools, so that one connection covers both.
//
// The two surfaces stay apart underneath. The gateway still accepts only its
// own audience, and an agent's token never leaves this server: each call goes
// on with a credential minted for that one call, for the same person, holding
// only the signals scopes they gave this agent. The gateway makes every
// decision it makes for its own clients.
type SignalsConfig struct {
	// Endpoint is where the gateway serves MCP inside the deployment.
	Endpoint string
	// Transport reaches it. Nil selects http.DefaultTransport.
	Transport http.RoundTripper
	// Authoring says that the gateway also offers ScopeInsightsWrite.
	Authoring bool
}

type signals struct {
	endpoint string
	client   *http.Client
}

func newSignals(cfg *SignalsConfig) (*signals, error) {
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("mcp: SignalsConfig.Endpoint must be an absolute HTTP(S) URL, got %q", cfg.Endpoint)
	}
	return &signals{endpoint: cfg.Endpoint, client: &http.Client{
		Transport: cfg.Transport,
		Timeout:   signalsTimeout,
		// The credential is for this endpoint and nowhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// scopesWithSignals adds what the gateway can grant to what this surface does.
func scopesWithSignals(own []Scope, cfg *SignalsConfig) []Scope {
	scopes := append(slices.Clone(own), ScopeObserve)
	if cfg.Authoring {
		scopes = append(scopes, ScopeInsightsWrite)
	}
	return scopes
}

// withSignals adds the gateway's tools and resources for agents that were let
// look at signals. For every other agent, those connected before signals were
// switched on included, nothing changes.
func (s *Server) withSignals(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
	return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
		principal := auth.PrincipalFromContext(ctx)
		if !principalHasScope(principal, ScopeObserve) {
			return next(ctx, method, req)
		}
		switch params := req.GetParams().(type) {
		case *sdkmcp.CallToolParamsRaw:
			if _, own := s.registry.Lookup(params.Name); !own {
				return s.callSignalsTool(ctx, principal, params)
			}
		case *sdkmcp.ReadResourceParams:
			if !ownResource(params.URI) {
				return forwardSignals[sdkmcp.ReadResourceResult](ctx, s, principal, method, map[string]any{"uri": params.URI})
			}
		}
		result, err := next(ctx, method, req)
		if err != nil {
			return result, err
		}
		s.addSignals(ctx, principal, method, result)
		return result, nil
	}
}

// addSignals completes this surface's own answer in place. When the gateway
// does not answer, the agent keeps everything else it was let use.
func (s *Server) addSignals(ctx context.Context, principal *auth.Principal, method string, result sdkmcp.Result) {
	switch own := result.(type) {
	case *sdkmcp.InitializeResult:
		own.Instructions = signalsInstructions(own.Instructions)
	case *sdkmcp.DiscoverResult:
		own.Instructions = signalsInstructions(own.Instructions)
	case *sdkmcp.ListToolsResult:
		s.addSignalsTools(ctx, principal, method, own)
	case *sdkmcp.ListResourcesResult:
		s.addSignalsResources(ctx, principal, method, own)
	}
}

func (s *Server) addSignalsTools(ctx context.Context, principal *auth.Principal, method string, own *sdkmcp.ListToolsResult) {
	if own.NextCursor != "" {
		return
	}
	if !principalHasScope(principal, ScopeRead) && !principalHasScope(principal, ScopeWrite) {
		own.Tools = nil
	}
	more, err := forwardSignals[sdkmcp.ListToolsResult](ctx, s, principal, method, map[string]any{})
	if err != nil {
		log.FromContext(ctx).Error(err, "Failed to list signals tools")
		return
	}
	for _, tool := range more.Tools {
		if _, taken := s.registry.Lookup(tool.Name); !taken {
			own.Tools = append(own.Tools, tool)
		}
	}
}

func (s *Server) addSignalsResources(ctx context.Context, principal *auth.Principal, method string, own *sdkmcp.ListResourcesResult) {
	if own.NextCursor != "" {
		return
	}
	more, err := forwardSignals[sdkmcp.ListResourcesResult](ctx, s, principal, method, map[string]any{})
	if err != nil {
		log.FromContext(ctx).Error(err, "Failed to list signals resources")
		return
	}
	own.Resources = append(own.Resources, more.Resources...)
}

// signalsInstructions keeps the whole text inside what Claude Code reads; the
// complete dashboard rules are in the get_insights_schema notes.
func signalsInstructions(fleet string) string {
	return strings.Join(append([]string{fleet, "Logs, metrics, traces and dashboards are here too."}, observeQueryInstructions()...), " ") +
		" Before authoring, call get_insights_schema for the dashboard rules."
}

func ownResource(uri string) bool {
	return uri == consoleResourceURI || strings.HasPrefix(uri, "paprika://")
}

func (s *Server) callSignalsTool(ctx context.Context, principal *auth.Principal, params *sdkmcp.CallToolParamsRaw) (sdkmcp.Result, error) {
	arguments := params.Arguments
	if len(arguments) == 0 {
		arguments = json.RawMessage(`{}`)
	}
	result, err := forwardSignals[signalsToolResult](ctx, s, principal, "tools/call", map[string]any{"name": params.Name, "arguments": arguments})
	var refusal *sdkjsonrpc.Error
	switch {
	case err == nil:
		return &result.CallToolResult, nil
	case errors.As(err, &refusal):
		return nil, refusal
	case errors.Is(err, errSignalsBusy):
		return toolErrorText("Too many signals queries at once. Wait a few seconds, then try again."), nil
	default:
		log.FromContext(ctx).Error(err, "Signals tool call failed", "tool", params.Name)
		return toolErrorText("Signals did not answer. Try again; if it keeps happening, the observability gateway needs a look."), nil
	}
}

func toolErrorText(message string) *sdkmcp.CallToolResult {
	return &sdkmcp.CallToolResult{IsError: true, Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: message}}}
}

// signalsToolResult keeps the structured part exactly as the gateway wrote it.
// Decoding it into Go values would round large integers.
type signalsToolResult struct{ sdkmcp.CallToolResult }

func (r *signalsToolResult) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &r.CallToolResult); err != nil {
		return fmt.Errorf("decode tool result: %w", err)
	}
	var exact struct {
		StructuredContent json.RawMessage `json:"structuredContent"`
	}
	if err := json.Unmarshal(data, &exact); err != nil {
		return fmt.Errorf("decode structured tool result: %w", err)
	}
	if len(exact.StructuredContent) > 0 {
		r.StructuredContent = exact.StructuredContent
	}
	return nil
}

var errSignalsBusy = errors.New("mcp: the signals rate limit is full")

// forwardSignals asks the gateway one thing for principal. A *sdkjsonrpc.Error
// is the gateway's own refusal, meant for the agent; any other error is a
// failure to get an answer, and its text stays in this server's log.
func forwardSignals[T any](ctx context.Context, s *Server, principal *auth.Principal, method string, params any) (*T, error) {
	ctx, cleanup := linkProtocolRequestContext(ctx)
	defer cleanup()
	raw, err := s.askSignals(ctx, principal, method, params)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Result json.RawMessage   `json:"result"`
		Error  *sdkjsonrpc.Error `json:"error"`
	}
	if err = json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("mcp: decode signals answer: %w", err)
	}
	if answer.Error != nil {
		return nil, answer.Error
	}
	result := new(T)
	if err = json.Unmarshal(answer.Result, result); err != nil {
		return nil, fmt.Errorf("mcp: decode signals result: %w", err)
	}
	return result, nil
}

func (s *Server) askSignals(ctx context.Context, principal *auth.Principal, method string, params any) ([]byte, error) {
	credential, err := s.mintSignalsCredential(principal)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return nil, fmt.Errorf("mcp: encode signals request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.signals.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("mcp: build signals request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+credential)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(request.Header))
	response, err := s.signals.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("mcp: reach signals: %w", err)
	}
	defer response.Body.Close() //nolint:errcheck // read-only body
	if response.StatusCode == http.StatusTooManyRequests {
		return nil, errSignalsBusy
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mcp: signals answered HTTP %d", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, signalsMaxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("mcp: read signals answer: %w", err)
	}
	if len(raw) > signalsMaxResponse {
		return nil, errors.New("mcp: signals answer is too large")
	}
	return raw, nil
}

// mintSignalsCredential is mintConsoleCredential for the gateway: the same
// person, for one call. Unlike the console, the gateway enforces scopes, so
// the credential carries the signals scopes this agent holds and no other.
func (s *Server) mintSignalsCredential(p *auth.Principal) (string, error) {
	var held []Scope
	for _, scope := range []Scope{ScopeObserve, ScopeInsightsWrite} {
		if s.supportsScope(scope) && principalHasScope(p, scope) {
			held = append(held, scope)
		}
	}
	scopeStr := scopesToString(held)
	key := hashInternalCredentialKey(s.secret, ObservabilityTokenAudience, s.publicURL, scopeStr, p)
	return s.credCache.getOrMint(key, func() (string, error) {
		token, err := auth.IssueTokenWithOptions(auth.TokenOptions{
			Subject:       p.Subject,
			Email:         p.Email,
			EmailVerified: p.EmailVerified,
			Name:          p.Name,
			Groups:        append([]string{}, p.Groups...),
			Agent:         cmp.Or(p.Agent, unnamedAgent),
			Audience:      ObservabilityTokenAudience,
			Issuer:        s.publicURL,
			Scope:         scopeStr,
			TTL:           consoleCredentialTTL,
			Secret:        s.secret,
		})
		if err != nil {
			return "", fmt.Errorf("mcp: mint signals credential: %w", err)
		}
		return token, nil
	})
}

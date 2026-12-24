package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/cache"
)

const (
	signalsIssuer = "https://paprika.example.test"
	exactInteger  = "9007199254740993"
)

var signalsSecret = []byte("signals-test-secret-signals-test-secret")

func signalsTestTool(name string, scope Scope, invoke InvokeFunc) Tool {
	return Tool{Name: name, Description: name, Scope: scope, InputSchema: json.RawMessage(`{"type":"object"}`), Invoke: invoke}
}

func signalsTestServer(t *testing.T, cfg *ServerConfig, tools ...Tool) *Server {
	t.Helper()
	store, err := cache.New(t.Context(), cache.Config{Backend: cache.BackendMemory})
	require.NoError(t, err)
	cfg.Registry = NewRegistry()
	for i := range tools {
		require.NoError(t, cfg.Registry.Register(tools[i]))
	}
	audience := cfg.Audience
	if audience == "" {
		audience = MCPTokenAudience
	}
	cfg.Authenticator, err = auth.NewSelfSignedAuthenticatorForAudience(signalsSecret, audience, signalsIssuer)
	require.NoError(t, err)
	cfg.Confirmer = NewConfirmer(store, time.Minute)
	cfg.Cache, cfg.Secret, cfg.PublicURL, cfg.AllowDynamicRegistrationOnly = store, signalsSecret, signalsIssuer, true
	srv, err := NewServer(*cfg)
	require.NoError(t, err)
	return srv
}

// newSignalsPair is the fleet's surface with a real gateway surface behind it.
// The gateway's tools answer with who asked and an integer floats can't hold.
func newSignalsPair(t *testing.T) (fleet *Server, gateway http.Handler) {
	t.Helper()
	who := func(ctx context.Context, _ v1connect.PaprikaServiceClient, args json.RawMessage) (any, error) {
		p := auth.PrincipalFromContext(ctx)
		return map[string]any{"subject": p.Subject, "groups": p.Groups, "scopes": p.Scopes, "args": args, "exact": json.RawMessage(exactInteger)}, nil
	}
	gateway = signalsTestServer(t, &ServerConfig{
		Audience: ObservabilityTokenAudience, RoutePrefix: "/observe", ProtocolPath: "/observe/mcp",
		SupportedScopes: []Scope{ScopeObserve, ScopeInsightsWrite}, DisableConsoleResources: true,
	}, signalsTestTool("query_metrics", ScopeObserve, who), signalsTestTool("create_dashboard", ScopeInsightsWrite, who)).Handler()
	upstream := httptest.NewServer(gateway)
	t.Cleanup(upstream.Close)
	fleet = signalsTestServer(t, &ServerConfig{Signals: &SignalsConfig{Endpoint: upstream.URL + "/observe/mcp", Authoring: true}},
		signalsTestTool("fleet_status", ScopeRead, func(context.Context, v1connect.PaprikaServiceClient, json.RawMessage) (any, error) {
			return map[string]any{"ok": true}, nil
		}))
	return fleet, gateway
}

func signalsToken(t *testing.T, audience string, scopes ...Scope) string {
	t.Helper()
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{
		Subject: "robin", Email: "robin@example.test", Groups: []string{"team-a"},
		Audience: audience, Issuer: signalsIssuer, Scope: scopesToString(scopes), TTL: time.Minute, Secret: signalsSecret,
	})
	require.NoError(t, err)
	return token
}

func askMCP(t *testing.T, h http.Handler, token, method, params string) (code int, body string) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func listedTools(t *testing.T, h http.Handler, token string) []string {
	t.Helper()
	_, body := askMCP(t, h, token, "tools/list", `{}`)
	var answer struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &answer), body)
	names := make([]string, 0, len(answer.Result.Tools))
	for _, tool := range answer.Result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestSignalsToolsFollowWhatTheAgentWasAllowed(t *testing.T) {
	fleet, _ := newSignalsPair(t)
	h := fleet.Handler()

	for _, tc := range []struct {
		name   string
		scopes []Scope
		want   []string
	}{
		{"an agent from before signals were on sees what it always did", []Scope{ScopeRead, ScopeWrite}, []string{"fleet_status"}},
		{"both", []Scope{ScopeRead, ScopeObserve}, []string{"fleet_status", "create_dashboard", "query_metrics"}},
		{"signals alone", []Scope{ScopeObserve}, []string{"create_dashboard", "query_metrics"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, listedTools(t, h, signalsToken(t, MCPTokenAudience, tc.scopes...)))
		})
	}
}

func TestSignalsCallsCarryThePersonAndOnlyTheirSignalsScopes(t *testing.T) {
	fleet, _ := newSignalsPair(t)
	code, body := askMCP(t, fleet.Handler(), signalsToken(t, MCPTokenAudience, ScopeRead, ScopeWrite, ScopeObserve), "tools/call", `{"name":"query_metrics","arguments":{"expr":"up"}}`)
	require.Equal(t, http.StatusOK, code)
	var answer struct {
		Result struct {
			IsError           bool            `json:"isError"`
			StructuredContent json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &answer), body)
	assert.False(t, answer.Result.IsError)
	assert.JSONEq(t, `{"subject":"robin","groups":["team-a"],"scopes":["paprika:observe"],"args":{"expr":"up"},"exact":`+exactInteger+`}`, string(answer.Result.StructuredContent))
	assert.Contains(t, string(answer.Result.StructuredContent), exactInteger, "large integers must not be rounded on the way")
}

func TestSignalsCallsNeedTheirOwnScopes(t *testing.T) {
	fleet, _ := newSignalsPair(t)
	h := fleet.Handler()

	_, body := askMCP(t, h, signalsToken(t, MCPTokenAudience, ScopeRead, ScopeWrite), "tools/call", `{"name":"query_metrics","arguments":{}}`)
	assert.Contains(t, body, "unknown tool", "fleet scopes reach no signals")

	_, body = askMCP(t, h, signalsToken(t, MCPTokenAudience, ScopeObserve), "tools/call", `{"name":"create_dashboard","arguments":{}}`)
	assert.Contains(t, body, "scope", "looking at signals does not make dashboards")
	assert.NotContains(t, body, "structuredContent")

	_, body = askMCP(t, h, signalsToken(t, MCPTokenAudience, ScopeObserve), "tools/call", `{"name":"fleet_status","arguments":{}}`)
	assert.Contains(t, body, "scope", "signals scopes reach no fleet tool")

	_, body = askMCP(t, h, signalsToken(t, MCPTokenAudience, ScopeObserve), "tools/call", `{"name":"no_such_tool","arguments":{}}`)
	assert.Contains(t, body, "unknown tool")
}

func TestSignalsKeepSeparateAudiences(t *testing.T) {
	fleet, gateway := newSignalsPair(t)
	every := []Scope{ScopeRead, ScopeWrite, ScopeObserve, ScopeInsightsWrite}
	code, _ := askMCP(t, gateway, signalsToken(t, MCPTokenAudience, every...), "tools/list", `{}`)
	assert.Equal(t, http.StatusUnauthorized, code, "the gateway takes no token of the fleet's surface")
	code, _ = askMCP(t, fleet.Handler(), signalsToken(t, ObservabilityTokenAudience, every...), "tools/list", `{}`)
	assert.Equal(t, http.StatusUnauthorized, code, "the fleet's surface takes no token of the gateway")
}

func TestSignalsOutageLeavesTheFleetWorking(t *testing.T) {
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "internal detail", http.StatusBadGateway)
	}))
	defer down.Close()
	fleet := signalsTestServer(t, &ServerConfig{Signals: &SignalsConfig{Endpoint: down.URL}},
		signalsTestTool("fleet_status", ScopeRead, func(context.Context, v1connect.PaprikaServiceClient, json.RawMessage) (any, error) {
			return map[string]any{"ok": true}, nil
		}))
	token := signalsToken(t, MCPTokenAudience, ScopeRead, ScopeObserve)
	assert.Equal(t, []string{"fleet_status"}, listedTools(t, fleet.Handler(), token))
	_, body := askMCP(t, fleet.Handler(), token, "tools/call", `{"name":"query_metrics","arguments":{}}`)
	assert.Contains(t, body, `"isError":true`)
	assert.Contains(t, body, "Signals did not answer")
	assert.NotContains(t, body, "internal detail")
}

func TestSignalsConfigRejectsABadEndpoint(t *testing.T) {
	for _, endpoint := range []string{"", "gateway:8090", "ftp://gateway/observe/mcp"} {
		_, err := newSignals(&SignalsConfig{Endpoint: endpoint})
		require.Error(t, err, endpoint)
	}
}

func TestSignalsScopesAreOffered(t *testing.T) {
	fleet, _ := newSignalsPair(t)
	assert.Equal(t, []string{"paprika:read", "paprika:write", "paprika:observe", "paprika:insights:write"}, fleet.scopesSupported())
	readOnly := signalsTestServer(t, &ServerConfig{Signals: &SignalsConfig{Endpoint: "http://gateway/observe/mcp"}})
	assert.Equal(t, []string{"paprika:read", "paprika:write", "paprika:observe"}, readOnly.scopesSupported())
}

func TestSignalsInstructionsFitClaudeCodeLimit(t *testing.T) {
	_, fleet := serverDescriptionAndInstructions(false, []Scope{ScopeRead, ScopeWrite})
	assert.LessOrEqual(t, len(utf16.Encode([]rune(signalsInstructions(fleet)))), 4000)
}

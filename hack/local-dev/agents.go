package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/mcp"
)

// localConsoleAuthenticator treats a browser without a session as the local
// operator, because this console has no sign-in. A real session still wins.
type localConsoleAuthenticator struct {
	signedIn auth.Authenticator
}

func (a localConsoleAuthenticator) Authenticate(ctx context.Context) (*auth.Principal, error) {
	if principal, err := a.signedIn.Authenticate(ctx); err == nil && principal.Subject != "" {
		return principal, nil
	}
	return &auth.Principal{
		Subject: "local-operator", Email: "local-operator@paprika.local", Name: "Local Operator", Groups: []string{"paprika-admins"},
	}, nil
}

// newLocalObserveMCPProxy sends Insights' own Observe session to this stack's
// Observe server. The token Insights carries is a placeholder, so it is dropped
// and the server signs the local operator in, as it does for any local client.
func newLocalObserveMCPProxy(listenURL string) http.Handler {
	target, err := url.Parse(listenURL)
	if err != nil {
		return http.NotFoundHandler()
	}
	return &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Header.Del("Authorization")
	}}
}

// seedLocalAgents connects a few agents through the real sign-in, so Connected
// agents has something to show and to end.
func seedLocalAgents(ctx context.Context, mux http.Handler, publicURL string) error {
	client := &http.Client{Transport: mcp.NewInProcessTransport(mux)}
	for _, agent := range []struct{ name, redirect, prefix, scopes string }{
		{"Claude Code", "http://127.0.0.1:53682/callback", "/mcp", "paprika:read"},
		{"Codex", "http://127.0.0.1:1455/auth/callback", "/mcp", "paprika:read paprika:write"},
		{"Claude Code", "http://127.0.0.1:53682/callback", localObservePrefix, "paprika:observe"},
	} {
		if err := connectLocalAgent(ctx, client, publicURL+agent.prefix, agent.name, agent.redirect, strings.Fields(agent.scopes)); err != nil {
			return fmt.Errorf("connect sample agent %s: %w", agent.name, err)
		}
	}
	return nil
}

func connectLocalAgent(ctx context.Context, client *http.Client, base, name, redirect string, scopes []string) error {
	const verifier = "paprika-local-dev-sample-agent-code-verifier-0123456789"
	challenge := sha256.Sum256([]byte(verifier))
	var registered struct {
		ClientID string `json:"client_id"` //nolint:tagliatelle // RFC 7591 field name.
	}
	if err := postLocalJSON(ctx, client, base+"/register", map[string]any{"redirect_uris": []string{redirect}, "client_name": name}, &registered); err != nil {
		return err
	}
	var approved struct {
		RedirectTo string `json:"redirectTo"`
	}
	if err := postLocalJSON(ctx, client, base+"/authorize/consent", map[string]any{
		"client_id": registered.ClientID, "redirect_uri": redirect, "scopes": scopes,
		"code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256",
	}, &approved); err != nil {
		return err
	}
	destination, err := url.Parse(approved.RedirectTo)
	if err != nil {
		return fmt.Errorf("parse consent redirect: %w", err)
	}
	form := url.Values{
		"grant_type": {"authorization_code"}, "client_id": {registered.ClientID}, "redirect_uri": {redirect},
		"code": {destination.Query().Get("code")}, "code_verifier": {verifier},
	}
	return postLocal(ctx, client, base+"/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), nil)
}

func postLocalJSON(ctx context.Context, client *http.Client, target string, body, into any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode request: %w", err)
	}
	return postLocal(ctx, client, target, "application/json", bytes.NewReader(raw), into)
}

func postLocal(ctx context.Context, client *http.Client, target, contentType string, body io.Reader, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, body)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("post %s: %w", req.URL.Path, err)
	}
	defer func() { closeLogged("sample agent response", resp.Body.Close) }()
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("post %s: status %d", req.URL.Path, resp.StatusCode)
	}
	if into == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		return fmt.Errorf("decode %s: %w", req.URL.Path, err)
	}
	return nil
}

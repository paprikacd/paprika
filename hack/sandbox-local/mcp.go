package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/mcp"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/audit"
	"github.com/benebsworth/paprika/internal/cache"
)

// Mount the fleet MCP on the same loopback listener as the UI. Use the same
// workload RPC handler and namespaced Kubernetes identity as the lab console.
func mountWorkloadMCP(ctx context.Context, mux *http.ServeMux, rpc http.Handler, origin string) error {
	tokenFile := os.Getenv("PAPRIKA_AGENT_MCP_TOKEN_FILE")
	if tokenFile == "" {
		return nil
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return fmt.Errorf("generate signing secret: %w", err)
	}
	authn, err := auth.NewSelfSignedAuthenticatorForAudience(secret, mcp.MCPTokenAudience, origin)
	if err != nil {
		return fmt.Errorf("configure workload authentication: %w", err)
	}
	store, err := cache.New(ctx, cache.Config{Backend: cache.BackendMemory})
	if err != nil {
		return fmt.Errorf("create confirmation store: %w", err)
	}
	registry := mcp.NewRegistry()
	if regErr := mcp.RegisterWorkloadTools(registry); regErr != nil {
		return fmt.Errorf("register workload tools: %w", regErr)
	}
	client := v1connect.NewPaprikaServiceClient(&http.Client{Transport: mcp.NewInProcessTransport(rpc)}, "http://mcp-in-process")
	server, err := mcp.NewServer(mcp.ServerConfig{
		Registry: registry, Client: client, PublicURL: origin, Secret: secret,
		Authenticator: authn, Cache: store, Confirmer: mcp.NewConfirmer(store, time.Minute),
		Auditor: audit.NoopAuditor{}, AllowDynamicRegistrationOnly: true, DisableConsoleResources: true,
	})
	if err != nil {
		return fmt.Errorf("start workload MCP: %w", err)
	}
	if tokenErr := writeLabTokens(tokenFile, origin, secret); tokenErr != nil {
		return tokenErr
	}
	mux.Handle("/mcp", server.Handler())
	return nil
}

func writeLabTokens(tokenFile, origin string, secret []byte) error {
	tokens := map[string]string{}
	for name, scope := range map[string]string{"reader": string(mcp.ScopeRead), "editor": string(mcp.ScopeRead) + " " + string(mcp.ScopeWrite)} {
		token, issueErr := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "sandbox-lab-" + name, Audience: mcp.MCPTokenAudience,
			Issuer: origin, Scope: scope, TTL: 20 * time.Minute, Groups: []string{}, Secret: secret})
		if issueErr != nil {
			return fmt.Errorf("issue lab credential: %w", issueErr)
		}
		tokens[name] = token
	}
	file, err := os.OpenFile(tokenFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // Explicit caller-owned path inside the private test directory.
	if err != nil {
		return fmt.Errorf("create private MCP credential file: %w", err)
	}
	if writeErr := errors.Join(json.NewEncoder(file).Encode(tokens), file.Close()); writeErr != nil {
		return fmt.Errorf("write lab credentials: %w", writeErr)
	}
	return nil
}

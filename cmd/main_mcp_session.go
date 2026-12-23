package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-logr/logr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/mcp"
	"github.com/benebsworth/paprika/internal/cache"
)

// newDirectMCPClient builds a client whose reads bypass informer snapshots,
// which single-use grants and just-changed groups can't be read from.
func newDirectMCPClient(cfg *cliConfig, clients *apiClients) (client.Client, error) {
	direct, err := client.New(negotiateProtobuf(clients.restConfig), client.Options{Scheme: clients.client.Scheme()})
	if err != nil {
		return nil, fmt.Errorf("create MCP session client: %w", err)
	}
	return namespaceScopedAPIClient(direct, cfg.APINamespace), nil
}

func newAPIMCPCache(ctx context.Context, cfg *cliConfig, clients *apiClients, log logr.Logger) (*cache.Cache, error) {
	local, err := newCacheFromConfig(ctx, cfg.cacheConfig(), log)
	if err != nil {
		return nil, fmt.Errorf("create MCP cache: %w", err)
	}
	if cfg.MCPSessionSecret == "" && cfg.MCPSessionNamespace == "" {
		return local, nil
	}
	direct, err := newDirectMCPClient(cfg, clients)
	if err != nil {
		return local, err
	}
	persistent, err := newMCPSessionCache(ctx, cfg, direct, "/mcp", clients.authCfg.TokenSecret)
	if err != nil {
		return local, err
	}
	if err := local.Close(); err != nil {
		return local, fmt.Errorf("close temporary MCP cache: %w", err)
	}
	return persistent, nil
}

// mcpIdentityResource binds the shared identity Secret to this deployment. It is
// not under one surface's path because both surfaces use it.
const mcpIdentityResource = "/mcp-identities"

// newSharedMCPIdentityStore opens the Secret holding the groups people last
// signed in with. The API server writes it at sign-in and both agent surfaces
// read it when an agent renews. It returns nil when none is configured; a
// surface then keeps identities in its own cache.
func newSharedMCPIdentityStore(ctx context.Context, cfg *cliConfig, objects client.Client, secret []byte) (*mcp.IdentityStore, error) {
	if cfg.MCPIdentitySecret == "" && cfg.MCPIdentityNamespace == "" {
		return nil, nil
	}
	if cfg.MCPIdentitySecret == "" || cfg.MCPIdentityNamespace == "" {
		return nil, errors.New("MCP identity Secret and namespace must both be configured")
	}
	resource := strings.TrimRight(cfg.MCPPublicURL, "/") + mcpIdentityResource
	store, err := cache.NewKubernetesSecretCache(ctx, objects, cfg.MCPIdentityNamespace, cfg.MCPIdentitySecret, resource, secret)
	if err != nil {
		return nil, fmt.Errorf("configure shared MCP identities: %w", err)
	}
	return mcp.NewIdentityStore(store, cfg.MCPSignInMaxAge), nil
}

// newAPIMCPIdentityStore picks where the API server records sign-ins: the
// shared Secret, else the fleet surface's own cache, else nowhere.
func newAPIMCPIdentityStore(ctx context.Context, cfg *cliConfig, clients *apiClients, mcpCache *cache.Cache) (*mcp.IdentityStore, error) {
	if cfg.MCPIdentitySecret == "" && cfg.MCPIdentityNamespace == "" {
		if mcpCache == nil {
			return nil, nil
		}
		return mcp.NewIdentityStore(mcpCache, cfg.MCPSignInMaxAge), nil
	}
	direct, err := newDirectMCPClient(cfg, clients)
	if err != nil {
		return nil, err
	}
	return newSharedMCPIdentityStore(ctx, cfg, direct, clients.authCfg.TokenSecret)
}

// recordSignIns returns the observer that keeps identities current, or nil when
// there is nowhere to keep them. A sign-in never fails or waits long for it.
func recordSignIns(identities *mcp.IdentityStore) auth.SignInObserver {
	if identities == nil {
		return nil
	}
	return func(ctx context.Context, p *auth.Principal) {
		recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), signInRecordTimeout)
		defer cancel()
		if err := identities.Record(recordCtx, p); err != nil {
			ctrllog.FromContext(ctx).Error(err, "Failed to record a signed-in identity; agents renew by the previous one")
		}
	}
}

const signInRecordTimeout = 3 * time.Second

func newMCPSessionCache(ctx context.Context, cfg *cliConfig, objects client.Client, protocolPath string, secret []byte) (*cache.Cache, error) {
	if cfg.MCPSessionSecret == "" || cfg.MCPSessionNamespace == "" {
		return nil, errors.New("MCP session Secret and namespace must both be configured")
	}
	resource := strings.TrimRight(cfg.MCPPublicURL, "/") + protocolPath
	store, err := cache.NewKubernetesSecretCache(ctx, objects, cfg.MCPSessionNamespace, cfg.MCPSessionSecret, resource, secret)
	if err != nil {
		return nil, fmt.Errorf("configure persistent MCP sessions: %w", err)
	}
	return store, nil
}

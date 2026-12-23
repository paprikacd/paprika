package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/benebsworth/paprika/internal/api/auth"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const TautauDashboardPath = "/api/observability/tautau"

// NewUsageDashboardHandler serves an operator-configured metrics snapshot to
// readers of the corresponding observability namespace. No caller can choose
// the collector, alter its query, or pass credentials to it.
func NewUsageDashboardHandler(ctx context.Context, cfg auth.Config, reader client.Reader, endpoint, namespace string) (http.Handler, error) {
	address, err := url.Parse(endpoint)
	if err != nil || address.Hostname() == "" || (address.Scheme != "http" && address.Scheme != "https") ||
		address.User != nil || address.RawQuery != "" || address.Fragment != "" || !cfg.Enabled || namespace == "" {
		return nil, errors.New("usage dashboard requires authentication, a namespace and a valid collector URL")
	}
	authenticator, err := auth.BuildAuthenticator(ctx, cfg)
	if err != nil {
		return nil, err
	}
	authorizer, err := auth.BuildAuthorizer(cfg, reader)
	if err != nil {
		return nil, err
	}
	return usageDashboardHandler(authenticator, authorizer, address.String(), namespace), nil
}

func usageDashboardHandler(authenticator auth.Authenticator, authorizer auth.Authorizer, address, namespace string) http.Handler {
	transport := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ctx := auth.WithRequest(r.Context(), r)
		principal, err := authenticator.Authenticate(ctx)
		if err != nil || principal == nil {
			http.Error(w, "Sign in to view usage", http.StatusUnauthorized)
			return
		}
		if err := authorizer.Authorize(ctx, principal, auth.ActionRead, auth.ResourceObservabilityProviders, namespace, ""); err != nil {
			http.Error(w, "Observability access required", http.StatusForbidden)
			return
		}
		payload, err := readUsageSnapshot(ctx, transport, address)
		if err != nil {
			http.Error(w, "Usage snapshot is unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	})
}

func readUsageSnapshot(ctx context.Context, transport *http.Client, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	response, err := transport.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("collector unavailable")
	}
	const maxSnapshot = 256 << 10
	data, err := io.ReadAll(io.LimitReader(response.Body, maxSnapshot+1))
	if err != nil || len(data) > maxSnapshot || !json.Valid(data) {
		return nil, errors.New("invalid collector snapshot")
	}
	return data, nil
}

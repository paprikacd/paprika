package observabilitygateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	apiserver "github.com/benebsworth/paprika/internal/api"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/mcp"
	"github.com/benebsworth/paprika/internal/insights"
	observe "github.com/benebsworth/paprika/internal/observabilitygateway"
)

func TestInsightsOperationsTools_AlertsInstancesAndEvents(t *testing.T) {
	t.Parallel()

	secret := bytes.Repeat([]byte("k"), 32)
	serviceToken := strings.Repeat("t", 48)
	const publicURL = "https://paprika.example.test"

	store, err := insights.OpenStore(t.TempDir())
	require.NoError(t, err)
	service, err := insights.NewServer(insights.Config{
		Token: serviceToken,
		Providers: []insights.ProviderConfig{
			{ID: "prom", Name: "Prometheus", Type: "prometheus", URL: "http://127.0.0.1:9090"},
		},
	}, store)
	require.NoError(t, err)
	upstream := httptest.NewServer(service.Handler())
	t.Cleanup(upstream.Close)

	// Seed two alert rules (one firing with occurrence, one normal) and two timeline events.
	putInsightsJSON(t, upstream.URL+"/api/alert-rules/checkout-5xx", serviceToken, map[string]any{
		"name":             "Checkout High 5xx",
		"providerId":       "prom",
		"query":            `sum(rate(http_requests_total{service="checkout-api",status=~"5.."}[5m]))`,
		"kind":             "metrics",
		"operator":         ">",
		"threshold":        2.0,
		"unit":             "%",
		"forMinutes":       1,
		"severity":         "critical",
		"enabled":          true,
		"state":            "firing",
		"service":          "checkout-api",
		"application":      map[string]string{"namespace": "commerce", "name": "checkout-api"},
		"dashboardId":      "checkout-api-overview",
		"dashboardPanelId": "error-rate-5xx",
		"occurrences": []map[string]any{{
			"id":          "occ-1",
			"instance":    "service=checkout-api",
			"labels":      map[string]string{"service": "checkout-api", "namespace": "commerce"},
			"state":       "firing",
			"value":       8.4,
			"count":       4,
			"firstSeenAt": time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339),
			"lastSeenAt":  time.Now().UTC().Format(time.RFC3339),
		}},
	})
	putInsightsJSON(t, upstream.URL+"/api/alert-rules/payments-ok", serviceToken, map[string]any{
		"name":        "Payments P99 Normal",
		"providerId":  "prom",
		"query":       `payments_p99`,
		"kind":        "metrics",
		"operator":    ">",
		"threshold":   250,
		"severity":    "warning",
		"enabled":     true,
		"state":       "normal",
		"service":     "payments-ledger",
		"application": map[string]string{"namespace": "payments", "name": "payments-ledger"},
		"dashboardId": "payments-ledger-slo",
	})
	putInsightsJSON(t, upstream.URL+"/api/events/evt-checkout-canary", serviceToken, map[string]any{
		"title":       "Checkout API canary rollout started",
		"category":    "deployment",
		"severity":    "info",
		"service":     "checkout-api",
		"dashboardId": "checkout-api-overview",
		"tags":        []string{"app:commerce/checkout-api", "canary"},
		"source":      "deploy",
		"timestamp":   time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339),
	})
	putInsightsJSON(t, upstream.URL+"/api/events/evt-payments-release", serviceToken, map[string]any{
		"title":       "Payments blue-green cutover",
		"category":    "release",
		"severity":    "info",
		"service":     "payments-ledger",
		"dashboardId": "payments-ledger-slo",
		"tags":        []string{"app:payments/payments-ledger"},
		"source":      "deploy",
		"timestamp":   time.Now().Add(-15 * time.Minute).UTC().Format(time.RFC3339),
	})

	authCfg := auth.Config{
		Enabled:     true,
		TokenSecret: secret,
		RBACRules: []auth.RBACRule{{
			Subjects:   []string{"group:readers"},
			Actions:    []string{"read"},
			Resources:  []string{"insights"},
			Namespaces: []string{"*"},
		}},
	}
	proxy, err := apiserver.NewInsightsProxy(t.Context(), authCfg, upstream.URL, serviceToken, apiserver.InsightsProxyOptions{ObservabilityIssuer: publicURL})
	require.NoError(t, err)
	authoring, err := observe.NewInsightsAuthoringClient(proxy, secret, publicURL, nil)
	require.NoError(t, err)

	registry := mcp.NewRegistry()
	require.NoError(t, observe.RegisterInsightsTools(registry, authoring, nil))

	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{
		Subject: "sre-reader",
		Email:   "sre@example.test",
		Name:    "SRE Reader",
		Groups:  []string{"readers"},
		Scopes:  []string{string(mcp.ScopeObserve)},
	})

	// 1. list_alert_rules filtered by application
	ruleTool, ok := registry.Lookup("list_alert_rules")
	require.True(t, ok)
	rawRules, err := ruleTool.Invoke(ctx, nil, json.RawMessage(`{"application":"commerce/checkout-api","state":"firing"}`))
	require.NoError(t, err)
	rulesJSON, err := json.Marshal(rawRules)
	require.NoError(t, err)
	var rulesResp struct {
		Total       int `json:"total"`
		FiringCount int `json:"firingCount"`
		Rules       []struct {
			ID           string `json:"id"`
			DashboardID  string `json:"dashboardId"`
			UIURL        string `json:"uiUrl"`
			DashboardURL string `json:"dashboardUrl"`
		} `json:"rules"`
	}
	require.NoError(t, json.Unmarshal(rulesJSON, &rulesResp))
	require.Equal(t, 1, rulesResp.Total)
	require.Equal(t, 1, rulesResp.FiringCount)
	require.Equal(t, "checkout-5xx", rulesResp.Rules[0].ID)
	require.Equal(t, "checkout-api-overview", rulesResp.Rules[0].DashboardID)
	require.Contains(t, rulesResp.Rules[0].UIURL, "panel=alerts")
	require.Contains(t, rulesResp.Rules[0].DashboardURL, "dashboard=checkout-api-overview")

	// 2. list_alert_instances filtered by application
	instTool, ok := registry.Lookup("list_alert_instances")
	require.True(t, ok)
	rawInst, err := instTool.Invoke(ctx, nil, json.RawMessage(`{"application":"commerce/checkout-api"}`))
	require.NoError(t, err)
	instJSON, err := json.Marshal(rawInst)
	require.NoError(t, err)
	var instResp struct {
		Total     int `json:"total"`
		Instances []struct {
			RuleID      string  `json:"ruleId"`
			DashboardID string  `json:"dashboardId"`
			Value       float64 `json:"value"`
		} `json:"instances"`
	}
	require.NoError(t, json.Unmarshal(instJSON, &instResp))
	require.Equal(t, 1, instResp.Total)
	require.Equal(t, "checkout-5xx", instResp.Instances[0].RuleID)
	require.Equal(t, "checkout-api-overview", instResp.Instances[0].DashboardID)
	require.InDelta(t, 8.4, instResp.Instances[0].Value, 0.01)

	// 3. list_events filtered by application
	evTool, ok := registry.Lookup("list_events")
	require.True(t, ok)
	rawEvents, err := evTool.Invoke(ctx, nil, json.RawMessage(`{"application":"commerce/checkout-api"}`))
	require.NoError(t, err)
	evJSON, err := json.Marshal(rawEvents)
	require.NoError(t, err)
	var evResp struct {
		Total  int `json:"total"`
		Events []struct {
			ID          string `json:"id"`
			DashboardID string `json:"dashboardId"`
		} `json:"events"`
	}
	require.NoError(t, json.Unmarshal(evJSON, &evResp))
	require.Equal(t, 1, evResp.Total)
	require.Equal(t, "evt-checkout-canary", evResp.Events[0].ID)
	require.Equal(t, "checkout-api-overview", evResp.Events[0].DashboardID)
}

func putInsightsJSON(t *testing.T, targetURL, token string, payload any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, targetURL, bytes.NewReader(raw))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

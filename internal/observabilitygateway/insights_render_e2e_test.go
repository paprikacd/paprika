package observabilitygateway_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	apiserver "github.com/benebsworth/paprika/internal/api"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/mcp"
	"github.com/benebsworth/paprika/internal/audit"
	"github.com/benebsworth/paprika/internal/cache"
	"github.com/benebsworth/paprika/internal/insights"
	observe "github.com/benebsworth/paprika/internal/observabilitygateway"
)

// TestInsightsRenderEndToEndOverMCP exercises the complete authoring, live
// query, and zero-browser native rendering workflow over real Streamable HTTP
// MCP (/observe/mcp): ListTools -> create_dashboard -> query_dashboard ->
// render_dashboard (2x PNG + SVG) -> render_chart (2x PNG).
func TestInsightsRenderEndToEndOverMCP(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	now := time.Now().UTC().Truncate(time.Minute)
	start := now.Add(-1 * time.Hour)

	// Deterministic local Prometheus + Tempo provider returning realistic
	// telemetry so query_dashboard and native render_dashboard/render_chart
	// run against real Insights server execution.
	telemetry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/search":
			tsNano := func(offsetSec int64) string {
				return strconv.FormatInt(now.Add(-time.Duration(offsetSec)*time.Second).UnixNano(), 10)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"traces": []map[string]any{
					{"traceID": "7f3a91c0e4b12801", "rootServiceName": "api-gateway", "rootTraceName": "POST /v1/orders", "startTimeUnixNano": tsNano(120), "durationMs": 42.6},
					{"traceID": "7f3a91c0e4b12802", "rootServiceName": "checkout", "rootTraceName": "gRPC AuthorizePayment", "startTimeUnixNano": tsNano(95), "durationMs": 118.4},
					{"traceID": "7f3a91c0e4b12803", "rootServiceName": "inventory", "rootTraceName": "SELECT stock_levels", "startTimeUnixNano": tsNano(60), "durationMs": 19.2},
					{"traceID": "7f3a91c0e4b12804", "rootServiceName": "api-gateway", "rootTraceName": "GET /v1/catalog", "startTimeUnixNano": tsNano(30), "durationMs": 14.8},
				},
			})
			return
		case "/api/v1/query_range":
			q := r.URL.Query().Get("query")
			buildPoints := func(base, amp, phase, drift float64) [][2]any {
				const count = 32
				pts := make([][2]any, 0, count)
				span := now.Sub(start).Seconds()
				for i := range count {
					frac := float64(i) / float64(count-1)
					ts := float64(start.Unix()) + frac*span
					val := base + amp*math.Sin(frac*2*math.Pi*2+phase) + drift*frac
					if val < 0 {
						val = 0
					}
					pts = append(pts, [2]any{ts, fmt.Sprintf("%.2f", val)})
				}
				return pts
			}
			var result []map[string]any
			switch {
			case strings.Contains(q, "http_requests_total"):
				result = []map[string]any{
					{"metric": map[string]string{"status": "2xx"}, "values": buildPoints(2840, 220, 0.3, 410)},
				}
			case strings.Contains(q, "error_ratio"):
				result = []map[string]any{
					{"metric": map[string]string{"status": "5xx"}, "values": buildPoints(0.42, 0.14, 1.1, -0.08)},
				}
			case strings.Contains(q, "latency_ms"):
				result = []map[string]any{
					{"metric": map[string]string{"quantile": "p50"}, "values": buildPoints(24, 3.5, 0.2, 2.0)},
					{"metric": map[string]string{"quantile": "p95"}, "values": buildPoints(68, 11.0, 0.8, 7.5)},
					{"metric": map[string]string{"quantile": "p99"}, "values": buildPoints(132, 24.0, 1.4, 14.0)},
				}
			case strings.Contains(q, "service_rps"):
				result = []map[string]any{
					{"metric": map[string]string{"service": "api-gateway"}, "values": buildPoints(1420, 60, 0.1, 80)},
					{"metric": map[string]string{"service": "checkout"}, "values": buildPoints(860, 45, 0.5, 40)},
					{"metric": map[string]string{"service": "catalog"}, "values": buildPoints(640, 30, 0.9, 25)},
					{"metric": map[string]string{"service": "inventory"}, "values": buildPoints(390, 20, 1.3, 15)},
				}
			default:
				result = []map[string]any{
					{"metric": map[string]string{"region": "us-east"}, "values": buildPoints(52, 0, 0, 0)},
					{"metric": map[string]string{"region": "eu-west"}, "values": buildPoints(33, 0, 0, 0)},
					{"metric": map[string]string{"region": "ap-south"}, "values": buildPoints(15, 0, 0, 0)},
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success",
				"data": map[string]any{
					"resultType": "matrix",
					"result":     result,
				},
			})
			return
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(telemetry.Close)

	documents, err := insights.OpenStore(t.TempDir())
	require.NoError(t, err)
	serviceToken := strings.Repeat("s", 48)
	service, err := insights.NewServer(insights.Config{
		Token: serviceToken,
		Providers: []insights.ProviderConfig{
			{ID: "prom", Name: "Prometheus", Type: "prometheus", URL: telemetry.URL},
			{ID: "tempo", Name: "Tempo", Type: "tempo", URL: telemetry.URL},
		},
	}, documents)
	require.NoError(t, err)
	serviceHTTP := httptest.NewServer(service.Handler())
	t.Cleanup(serviceHTTP.Close)

	secret := []byte(strings.Repeat("k", 64))
	rules := []auth.RBACRule{{
		Subjects:   []string{"operator"},
		Actions:    []string{"admin"},
		Resources:  []string{"insights"},
		Namespaces: []string{"*"},
	}}
	proxy, err := apiserver.NewInsightsProxy(
		ctx,
		auth.Config{Enabled: true, TokenSecret: secret, RBACRules: rules},
		serviceHTTP.URL,
		serviceToken,
		apiserver.InsightsProxyOptions{ObservabilityIssuer: providersRenderIssuer},
	)
	require.NoError(t, err)

	// No browser sidecar configured: native Go rendering is always active.
	authoring, err := observe.NewInsightsAuthoringClient(proxy, secret, "https://paprika.example.test", audit.NoopAuditor{})
	require.NoError(t, err)

	verifier, err := auth.NewSelfSignedAuthenticatorForAudience(secret, mcp.ObservabilityTokenAudience, providersRenderIssuer)
	require.NoError(t, err)
	registry := mcp.NewRegistry()
	require.NoError(t, observe.RegisterInsightsTools(registry, authoring, observe.NewUsageTracker()))

	storeCache, err := cache.New(ctx, cache.Config{Backend: cache.BackendMemory})
	require.NoError(t, err)
	t.Cleanup(func() { _ = storeCache.Close() })

	mcpServer, err := mcp.NewServer(mcp.ServerConfig{
		Registry:                registry,
		Authenticator:           verifier,
		Confirmer:               mcp.NewConfirmer(storeCache, time.Minute),
		Auditor:                 audit.NoopAuditor{},
		Cache:                   storeCache,
		Secret:                  secret,
		PublicURL:               providersRenderIssuer,
		ClientID:                "observe",
		RedirectURIs:            []string{"http://127.0.0.1/callback"},
		RoutePrefix:             "/observe",
		ProtocolPath:            "/observe/mcp",
		Audience:                mcp.ObservabilityTokenAudience,
		SupportedScopes:         []mcp.Scope{mcp.ScopeObserve, mcp.ScopeInsightsWrite},
		DisableConsoleResources: true,
		LinkRequestCancellation: true,
	})
	require.NoError(t, err)

	mux := http.NewServeMux()
	mux.Handle("/observe/mcp", mcpServer.Handler())
	front := httptest.NewServer(mux)
	t.Cleanup(front.Close)

	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{
		Subject:  "operator",
		Email:    "operator@example.test",
		Name:     "operator",
		Groups:   []string{"platform"},
		Audience: mcp.ObservabilityTokenAudience,
		Issuer:   providersRenderIssuer,
		Scope:    string(mcp.ScopeObserve) + " " + string(mcp.ScopeInsightsWrite),
		Secret:   secret,
		TTL:      time.Hour,
	})
	require.NoError(t, err)

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "mcp-e2e-verify", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &sdkmcp.StreamableClientTransport{
		Endpoint:             front.URL + "/observe/mcp",
		HTTPClient:           &http.Client{Transport: providersRenderBearer{token: token, base: http.DefaultTransport}},
		MaxRetries:           -1,
		DisableStandaloneSSE: true,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	// 1. Verify advertised MCP tool schemas include render_dashboard & render_chart with engine/format.
	listed, err := session.ListTools(ctx, &sdkmcp.ListToolsParams{})
	require.NoError(t, err)
	toolsByName := make(map[string]*sdkmcp.Tool, len(listed.Tools))
	for _, tool := range listed.Tools {
		toolsByName[tool.Name] = tool
	}
	for _, expected := range []string{"create_dashboard", "query_dashboard", "render_dashboard", "render_chart"} {
		require.Contains(t, toolsByName, expected, "expected MCP tool %q to be registered", expected)
	}
	for _, renderTool := range []string{"render_dashboard", "render_chart"} {
		rawSchema, marshalErr := json.Marshal(toolsByName[renderTool].InputSchema)
		require.NoError(t, marshalErr)
		require.Contains(t, string(rawSchema), `"engine"`)
		require.Contains(t, string(rawSchema), `"format"`)
	}

	// 2. Author a rich multi-signal Gamma-styled dashboard over MCP.
	dashboardDoc := map[string]any{
		"schemaVersion":   1,
		"id":              "checkout-live-overview",
		"title":           "Checkout Live Overview",
		"description":     "End-to-end MCP authoring, live multi-signal query, and pure-Go native render check.",
		"timeRange":       "1h",
		"refreshInterval": 0,
		"widgets": []map[string]any{
			{
				"id":         "rps",
				"title":      "Request Throughput",
				"type":       "stat",
				"providerId": "prom",
				"query":      "sum(rate(http_requests_total[5m]))",
				"unit":       "req/s",
				"layout":     map[string]any{"x": 0, "y": 0, "w": 6, "h": 3},
				"options":    map[string]any{"statIcon": "activity", "statTone": "accent", "sparklinePlacement": "side", "showSparkline": true},
			},
			{
				"id":         "err-rate",
				"title":      "5xx Error Ratio",
				"type":       "stat",
				"providerId": "prom",
				"query":      "avg(error_ratio)",
				"unit":       "%",
				"layout":     map[string]any{"x": 6, "y": 0, "w": 6, "h": 3},
				"options": map[string]any{
					"statIcon":           "shield",
					"statTone":           "subtle-fill",
					"sparklinePlacement": "background",
					"showSparkline":      true,
					"decimals":           2,
					"thresholds": []map[string]any{
						{"value": 0, "status": "ok", "label": "Healthy"},
						{"value": 1, "status": "warning", "label": "Elevated"},
						{"value": 5, "status": "critical", "label": "Breach"},
					},
				},
			},
			{
				"id":         "latency",
				"title":      "Checkout Latency Quantiles",
				"type":       "timeseries",
				"providerId": "prom",
				"query":      "latency_ms",
				"unit":       "ms",
				"layout":     map[string]any{"x": 0, "y": 3, "w": 8, "h": 5},
				"options": map[string]any{
					"display":     "area",
					"curve":       "monotone",
					"fillOpacity": 0.22,
					"gridX":       true,
					"legendStats": true,
					"referenceLines": []map[string]any{
						{"value": 120, "label": "SLO 120ms", "color": "#f59e0b"},
					},
				},
			},
			{
				"id":         "region-share",
				"title":      "Regional Traffic Share",
				"type":       "plugin",
				"pluginId":   "pie",
				"dataKind":   "metrics",
				"providerId": "prom",
				"query":      "region_share",
				"unit":       "%",
				"layout":     map[string]any{"x": 8, "y": 3, "w": 4, "h": 5},
				"options":    map[string]any{"pieCallout": true},
			},
			{
				"id":         "service-rps",
				"title":      "Throughput by Service",
				"type":       "bar",
				"providerId": "prom",
				"query":      "service_rps",
				"unit":       "req/s",
				"layout":     map[string]any{"x": 0, "y": 8, "w": 6, "h": 4},
				"options":    map[string]any{"barRadius": 6, "barGap": 0.25, "showValues": true},
			},
			{
				"id":         "recent-traces",
				"title":      "Recent Checkout Traces",
				"type":       "traces",
				"providerId": "tempo",
				"query":      `{ resource.service.name = "checkout" }`,
				"unit":       "ms",
				"layout":     map[string]any{"x": 6, "y": 8, "w": 6, "h": 4},
				"options":    map[string]any{"traceView": "list"},
			},
		},
	}

	created, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name:      "create_dashboard",
		Arguments: map[string]any{"document": dashboardDoc},
	})
	require.NoError(t, err)
	require.False(t, created.IsError, "create_dashboard failed: %v", textOf(t, created))

	// 3. Query all signals in one place over MCP.
	queried, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name:      "query_dashboard",
		Arguments: map[string]any{"id": "checkout-live-overview", "range": "1h"},
	})
	require.NoError(t, err)
	require.False(t, queried.IsError, "query_dashboard failed: %+v", queried.Content)
	queryTexts := textOf(t, queried)
	require.NotEmpty(t, queryTexts)
	require.Contains(t, queryTexts[0], "checkout-live-overview")
	require.Contains(t, queryTexts[0], "Request Throughput")
	require.Contains(t, queryTexts[0], "Recent Checkout Traces")

	// 4. Render the full dashboard as 2x HiDPI PNG via native Go engine (auto).
	renderDash, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "render_dashboard",
		Arguments: map[string]any{
			"id":    "checkout-live-overview",
			"width": 1512,
			"scale": 2,
			"theme": "dark",
			"range": "1h",
		},
	})
	require.NoError(t, err)
	require.False(t, renderDash.IsError, "render_dashboard PNG failed: %+v", renderDash.Content)
	require.Len(t, renderDash.Content, 2)
	dashImg, ok := renderDash.Content[1].(*sdkmcp.ImageContent)
	require.True(t, ok, "expected ImageContent, got %T", renderDash.Content[1])
	require.Equal(t, "image/png", dashImg.MIMEType)
	dashCfg, err := png.DecodeConfig(bytes.NewReader(dashImg.Data))
	require.NoError(t, err)
	require.Equal(t, 3024, dashCfg.Width)
	require.Greater(t, dashCfg.Height, 600)

	dashStructBytes, err := json.Marshal(renderDash.StructuredContent)
	require.NoError(t, err)
	var dashStruct map[string]any
	require.NoError(t, json.Unmarshal(dashStructBytes, &dashStruct))
	require.Equal(t, "native", dashStruct["source"])
	require.Equal(t, "not_run", dashStruct["visualStatus"])
	require.Equal(t, "image/png", dashStruct["mimeType"])

	// 5. Render the full dashboard as standalone light-mode vector SVG over MCP.
	renderSVG, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "render_dashboard",
		Arguments: map[string]any{
			"id":     "checkout-live-overview",
			"width":  1512,
			"theme":  "light",
			"format": "svg",
			"range":  "1h",
		},
	})
	require.NoError(t, err)
	require.False(t, renderSVG.IsError, "render_dashboard SVG failed: %+v", renderSVG.Content)
	require.Len(t, renderSVG.Content, 2)
	dashSVG, ok := renderSVG.Content[1].(*sdkmcp.EmbeddedResource)
	require.True(t, ok, "expected EmbeddedResource for SVG, got %T", renderSVG.Content[1])
	require.Equal(t, "image/svg+xml", dashSVG.Resource.MIMEType)
	require.True(t, strings.HasPrefix(dashSVG.Resource.Text, "<svg "))
	require.Contains(t, dashSVG.Resource.Text, "Checkout Live Overview")
	require.Contains(t, dashSVG.Resource.Text, "Checkout Latency Quantiles")

	// 6. Render a focused single chart at 2x PNG via render_chart over MCP.
	renderChart, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "render_chart",
		Arguments: map[string]any{
			"id":        "checkout-live-overview",
			"widget_id": "latency",
			"scale":     2,
			"theme":     "dark",
			"range":     "1h",
		},
	})
	require.NoError(t, err)
	require.False(t, renderChart.IsError, "render_chart failed: %+v", renderChart.Content)
	require.Len(t, renderChart.Content, 2)
	chartImg, ok := renderChart.Content[1].(*sdkmcp.ImageContent)
	require.True(t, ok, "expected ImageContent for render_chart, got %T", renderChart.Content[1])
	require.Equal(t, "image/png", chartImg.MIMEType)
	chartCfg, err := png.DecodeConfig(bytes.NewReader(chartImg.Data))
	require.NoError(t, err)
	require.Greater(t, chartCfg.Width, 1000)
	require.Greater(t, chartCfg.Height, 400)

	// Optional artifact dump for visual review when running manual verification.
	if dumpDir := strings.TrimSpace(os.Getenv("PAPRIKA_MCP_RENDER_DUMP_DIR")); dumpDir != "" {
		require.NoError(t, os.MkdirAll(dumpDir, 0o750))                                                                       //nolint:gosec // optional developer visual dump directory
		require.NoError(t, os.WriteFile(filepath.Join(dumpDir, "dashboard-dark-2x.png"), dashImg.Data, 0o600))                //nolint:gosec // optional developer visual dump directory
		require.NoError(t, os.WriteFile(filepath.Join(dumpDir, "dashboard-light.svg"), []byte(dashSVG.Resource.Text), 0o600)) //nolint:gosec // optional developer visual dump directory
		require.NoError(t, os.WriteFile(filepath.Join(dumpDir, "chart-latency-2x.png"), chartImg.Data, 0o600))                //nolint:gosec // optional developer visual dump directory
		t.Logf("Wrote MCP-rendered artifacts to %s (dash PNG %dx%d %dB, dash SVG %dB, chart PNG %dx%d %dB)",
			dumpDir, dashCfg.Width, dashCfg.Height, len(dashImg.Data), len(dashSVG.Resource.Text), chartCfg.Width, chartCfg.Height, len(chartImg.Data))
	}
}

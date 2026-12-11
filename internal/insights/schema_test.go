package insights

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	insightsschema "github.com/benebsworth/paprika/docs/design/insights"
)

func TestAuthoringSchemaReadOnlyCanonicalContract(t *testing.T) {
	var providerCalls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { providerCalls.Add(1) }))
	t.Cleanup(provider.Close)
	s, store := testService(t, ProviderConfig{ID: "metrics-provider-id", Name: "Metrics", Type: "prometheus", URL: provider.URL})
	before, err := os.ReadDir(store.dir)
	require.NoError(t, err)
	for _, kind := range []string{"dashboard", "widget", "saved_query"} {
		t.Run(kind, func(t *testing.T) {
			w := request(t, s.Handler(), http.MethodGet, "/api/schemas/"+kind, nil, nil)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Equal(t, "application/json", w.Header().Get("Content-Type"))
			require.LessOrEqual(t, w.Body.Len(), maxSchemaResponseBytes)
			var response authoringSchemaResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			require.Equal(t, 1, response.SchemaVersion)
			require.Equal(t, kind, response.Kind)
			expected, schemaErr := insightsschema.Document(kind)
			require.NoError(t, schemaErr)
			require.JSONEq(t, string(expected), string(response.Schema))
			require.NotEmpty(t, response.Examples)
			require.NotEmpty(t, response.Notes)
			switch kind {
			case "dashboard":
				require.NoError(t, validateDashboard("service-overview", response.Examples[0]))
			case "widget":
				for _, example := range response.Examples {
					require.NoError(t, validateDashboardWidgetShape(example), string(example))
				}
			case "saved_query":
				_, validationErr := validateSavedQuery("service-request-rate", response.Examples[0])
				require.NoError(t, validationErr)
			}
		})
	}
	after, err := os.ReadDir(store.dir)
	require.NoError(t, err)
	require.Equal(t, before, after, "schema reads must not create persisted documents")
	require.Empty(t, store.List())
	require.Empty(t, s.savedQueries.list(""))
	require.Zero(t, providerCalls.Load(), "schema reads must not execute provider queries")
}

func TestRecordAuthoringSchemaExamples(t *testing.T) {
	require.NoError(t, validateDashboardWidgetShape(json.RawMessage(schemaRecordWidgetExample)))
	query, err := validateSavedQuery("service-records", json.RawMessage(schemaRecordQueryExample))
	require.NoError(t, err)
	require.NoError(t, validateSQLTemplate("postgresql", query.Query))
	ranged, err := validateSavedQuery("service-history", json.RawMessage(schemaRangeRecordQueryExample))
	require.NoError(t, err)
	require.NoError(t, validateSQLTemplate("postgresql", ranged.Query))
	require.Contains(t, ranged.Query, `{"range":"start"}`)
	require.Contains(t, ranged.Query, `{"range":"end"}`)
	require.Len(t, authoringSchemaExamples("widget"), 10)
	require.Len(t, authoringSchemaExamples("saved_query"), 3)
}

func TestAuthoringSchemaDiscoversRichChartContracts(t *testing.T) {
	s, _ := testService(t)
	for _, kind := range []string{"dashboard", "widget"} {
		t.Run(kind, func(t *testing.T) {
			w := request(t, s.Handler(), http.MethodGet, "/api/schemas/"+kind, nil, nil)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			var response authoringSchemaResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			notes := strings.Join(response.Notes, "\n")
			require.Contains(t, notes, "options.seriesColors", "AI authors must discover how to style a time-series by exact metric labels")
			require.Contains(t, notes, "not underlying scrape or ingestion health")
			require.Contains(t, notes, "options.staleAfterSeconds")
			require.Contains(t, notes, "A time series hatches the time after that sample", "Time-series staleness must be discoverable")
			require.Contains(t, notes, `{"range":"start"}`, "SQL authors must discover request-range parameters")
			require.Contains(t, notes, "does not automatically filter SQL", "Do not imply that SQL follows dashboard time automatically")
			require.Contains(t, notes, "options.traceIconMode", "Trace icon options must be discoverable")
			require.Contains(t, notes, schemaPluginPointerNote, "dashboard and widget kinds must point at kind=plugin for plugin configuration")
			require.Contains(t, string(response.Schema), `"seriesColors"`)
			require.LessOrEqual(t, w.Body.Len(), maxSchemaResponseBytes)
		})
	}
	t.Run("plugin", func(t *testing.T) {
		w := request(t, s.Handler(), http.MethodGet, "/api/schemas/plugin", nil, nil)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var response authoringSchemaResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		notes := strings.Join(response.Notes, "\n")
		for _, plugin := range []string{"stacked-timeseries", "directional-traffic", "distribution-heatmap", "threshold-gauge", "connection-map", "geo-heatmap", "pipeline-topology", "incident-calendar", "status-grid", "uptime-calendar", "uptime-timeline", "small-multiples", "histogram", "box-plot", "scatter-quadrant", "lock-tree", "streamgraph"} {
			require.Contains(t, notes, plugin, "MCP authors must discover each installed rich plugin without inspecting UI code")
		}
		for _, contract := range []string{"legendDisplay?:compact|table", "legendPosition?:bottom|right", "seriesMode?:first|all", "columns?:1..12", "orientation?:horizontal|vertical", "maxSeries?:1..12", "maxColumns?:8..120", "density?:compact|comfortable", "showSearch?:boolean", "arithmetic mean", "query-side rates", "nonnegative", "numeric degrees", "Cycles remain explicit", "Days without observations stay unknown", "latency_ms/p95_ms/duration_ms"} {
			require.Contains(t, notes, contract)
		}
		require.Contains(t, notes, "cellStyles?:[{column:string,display:bar|bar-segments|color-text|color-background")
		require.Contains(t, notes, "sparkline string contains an ordered JSON array")
		require.Contains(t, notes, "filtering never rescales bars")
		for _, contract := range []string{"display=status-badge", "barColorMode=gradient|value", "unmapped and missing values remain neutral", "colorField?:string,colorMin?:number,colorMax?:number", "showStatus?:boolean", "showStatus defaults to false", "missing observation is Unknown"} {
			require.Contains(t, notes, contract)
		}
		require.Contains(t, notes, "colorMode?:intensity|thresholds", "Incident calendar coloring must be discoverable")
		require.Contains(t, notes, "sparkline cellStyle may set thresholdColumn", "Row-based sparkline coloring must be discoverable")
		require.Contains(t, notes, "config.showRowNumbers", "Displayed row numbering must be discoverable")
		require.Contains(t, notes, "colorScale?:linear|logarithmic", "Heatmap authors must discover logarithmic density coloring")
		require.Contains(t, notes, "keeping zero separate", "Logarithmic heatmap coloring must explain observed zero")
		require.Contains(t, notes, "options.thresholds color the aggregated daily value", "Describe the threshold input, not individual records")
		require.LessOrEqual(t, w.Body.Len(), maxSchemaResponseBytes)
	})
}

func TestRecordChartAuthoringExamplesCanBeSavedTogether(t *testing.T) {
	s, _ := testService(t)
	body, err := json.Marshal(map[string]any{
		"schemaVersion": 1, "id": "record-chart-overview", "title": "Record chart overview",
		"timeRange": "1h", "refreshInterval": 0,
		"widgets": []json.RawMessage{json.RawMessage(schemaStyledTableExample), json.RawMessage(schemaGroupedTreemapExample)},
	})
	require.NoError(t, err)
	require.NoError(t, validateDashboard("record-chart-overview", body))
	w := request(t, s.Handler(), http.MethodPut, "/api/dashboards/record-chart-overview", body, map[string]string{"If-None-Match": "*"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	etag := w.Header().Get("ETag")
	require.NotEmpty(t, etag)
	loaded := request(t, s.Handler(), http.MethodGet, "/api/dashboards/record-chart-overview", nil, nil)
	require.Equal(t, http.StatusOK, loaded.Code, loaded.Body.String())
	require.JSONEq(t, string(body), loaded.Body.String())
	stale := request(t, s.Handler(), http.MethodPut, "/api/dashboards/record-chart-overview", body, map[string]string{"If-Match": `"stale"`})
	require.Equal(t, http.StatusPreconditionFailed, stale.Code, stale.Body.String())
	require.Equal(t, etag, loaded.Header().Get("ETag"))
}

func TestRichMetricAuthoringExamplesCanBeSavedTogether(t *testing.T) {
	s, _ := testService(t, ProviderConfig{ID: "metrics-provider-id", Name: "Metrics", Type: "prometheus", URL: "http://127.0.0.1:1"})
	body, err := json.Marshal(map[string]any{
		"schemaVersion": 1, "id": "rich-chart-overview", "title": "Rich chart overview",
		"timeRange": "1h", "refreshInterval": 0,
		"widgets": []json.RawMessage{json.RawMessage(schemaStackedWidgetExample), json.RawMessage(schemaGaugeBankExample), json.RawMessage(schemaDistributionExample)},
	})
	require.NoError(t, err)
	require.NoError(t, validateDashboard("rich-chart-overview", body))
	w := request(t, s.Handler(), http.MethodPut, "/api/dashboards/rich-chart-overview", body, map[string]string{"If-None-Match": "*"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotEmpty(t, w.Header().Get("ETag"))
	loaded := request(t, s.Handler(), http.MethodGet, "/api/dashboards/rich-chart-overview", nil, nil)
	require.Equal(t, http.StatusOK, loaded.Code, loaded.Body.String())
	require.JSONEq(t, string(body), loaded.Body.String(), "rich widget configuration must survive document persistence")
}

func TestAuthoringSchemaExamplesCanBeSavedTogether(t *testing.T) {
	s, _ := testService(t, ProviderConfig{ID: "metrics-provider-id", Name: "Metrics", Type: "prometheus", URL: "http://127.0.0.1:1"})
	for _, example := range []struct{ path, body string }{
		{"/api/saved-queries/service-request-rate", schemaSavedQueryExample},
		{"/api/dashboards/service-overview", schemaDashboardExample},
	} {
		w := request(t, s.Handler(), http.MethodPut, example.path, []byte(example.body), map[string]string{"If-None-Match": "*"})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.NotEmpty(t, w.Header().Get("ETag"))
	}
}

func TestAuthoringSchemaRequiresAuthenticationAndKnownKind(t *testing.T) {
	s, _ := testService(t)
	for _, tc := range []struct {
		method, path, token string
		status              int
	}{
		{http.MethodGet, "/api/schemas/dashboard", "", http.StatusUnauthorized},
		{http.MethodGet, "/api/schemas/dashboard", "Bearer invalid", http.StatusUnauthorized},
		{http.MethodGet, "/api/schemas/provider", "Bearer " + testToken, http.StatusBadRequest},
		{http.MethodPost, "/api/schemas/dashboard", "Bearer " + testToken, http.StatusMethodNotAllowed},
	} {
		w := request(t, s.Handler(), tc.method, tc.path, nil, map[string]string{"Authorization": tc.token})
		require.Equal(t, tc.status, w.Code, w.Body.String())
	}
}

func TestDashboardTimeZoneValidation(t *testing.T) {
	// Canonical names and the links and Etc/GMT+-N names that both runtimes already accepted.
	for _, zone := range []string{"UTC", "GMT", "Zulu", "Etc/UTC", "Etc/GMT+5", "Europe/London", "America/New_York", "Asia/Calcutta", "US/Pacific"} {
		document, err := json.Marshal(zone)
		require.NoError(t, err)
		require.NoError(t, validateDashboard("demo", extendedDashboard("", `"timeZone":`+string(document))), zone)
	}
	// Matching is exact and case-sensitive, and the UI's list (time-zones.generated.ts) refuses the same spellings.
	for _, zone := range []string{
		"", "Local", "localtime", "Factory", "posixrules", "+05:30", "-08:00", "Not/AZone", " UTC", "../etc/passwd", strings.Repeat("A", 65),
		"europe/london", "EUROPE/LONDON", "utc", "gmt", "etc/utc", "zulu", "us/pacific", "asia/kolkata",
	} {
		document, err := json.Marshal(zone)
		require.NoError(t, err)
		require.Error(t, validateDashboard("demo", extendedDashboard("", `"timeZone":`+string(document))), "zone %q must be refused", zone)
	}
	require.Error(t, validateDashboard("demo", extendedDashboard("", `"timeZone":null`)), "null is not a zone")
	require.Error(t, validateDashboard("demo", extendedDashboard("", `"timeZone":5`)), "a number is not a zone")
}

func TestDashboardTimeZoneSavesAndLoads(t *testing.T) {
	s, _ := testService(t)
	body, err := json.Marshal(map[string]any{
		"schemaVersion": 1, "id": "zoned-overview", "title": "Zoned overview",
		"timeRange": "1h", "refreshInterval": 0, "timeZone": "Europe/London", "widgets": []any{},
	})
	require.NoError(t, err)
	require.NoError(t, validateDashboard("zoned-overview", body))
	w := request(t, s.Handler(), http.MethodPut, "/api/dashboards/zoned-overview", body, map[string]string{"If-None-Match": "*"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	loaded := request(t, s.Handler(), http.MethodGet, "/api/dashboards/zoned-overview", nil, nil)
	require.Equal(t, http.StatusOK, loaded.Code, loaded.Body.String())
	require.JSONEq(t, string(body), loaded.Body.String())
}

func TestTooltipViewHeightIncludesCompactHistory(t *testing.T) {
	for _, height := range []string{"80", "120", "320"} {
		require.NoError(t, validateDashboard("demo", extendedDashboard(`"type":"heatmap","options":{"tooltipView":{"type":"timeseries","height":`+height+`}}`, "")), height)
	}
	for _, height := range []string{"79", "81", "100"} {
		require.Error(t, validateDashboard("demo", extendedDashboard(`"type":"heatmap","options":{"tooltipView":{"type":"timeseries","height":`+height+`}}`, "")), height)
	}
}

func TestAuthoringSchemaDescribesDashboardTimeZone(t *testing.T) {
	s, _ := testService(t)
	w := request(t, s.Handler(), http.MethodGet, "/api/schemas/dashboard", nil, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var response authoringSchemaResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Contains(t, strings.Join(response.Notes, "\n"), "timeZone?:IANA time zone name", "authors must discover the dashboard zone option")
	require.Contains(t, string(response.Schema), `"timeZone"`)
	require.LessOrEqual(t, w.Body.Len(), maxSchemaResponseBytes)
}

func TestWidgetTooltipPlacementBounds(t *testing.T) {
	accepted := []string{
		`"tooltipPlacement":"auto"`, `"tooltipPlacement":"top"`, `"tooltipPlacement":"right"`, `"tooltipPlacement":"bottom"`, `"tooltipPlacement":"left"`,
		`"tooltipOffset":0`, `"tooltipOffset":40`, `"tooltipMaxWidth":220`, `"tooltipMaxWidth":640`, `"tooltipMaxHeight":160`, `"tooltipMaxHeight":800`,
	}
	for _, options := range accepted {
		require.NoError(t, validateDashboard("demo", extendedDashboard(`"type":"timeseries","options":{`+options+`}`, "")), options)
	}
	refused := []string{
		`"tooltipPlacement":"center"`, `"tooltipPlacement":"TOP"`, `"tooltipPlacement":""`,
		`"tooltipOffset":-1`, `"tooltipOffset":41`, `"tooltipOffset":"8"`,
		`"tooltipMaxWidth":219`, `"tooltipMaxWidth":641`,
		`"tooltipMaxHeight":159`, `"tooltipMaxHeight":801`,
	}
	for _, options := range refused {
		require.Error(t, validateDashboard("demo", extendedDashboard(`"type":"timeseries","options":{`+options+`}`, "")), options)
	}
}

func TestAuthoringSchemaDescribesTooltipPlacement(t *testing.T) {
	s, _ := testService(t)
	w := request(t, s.Handler(), http.MethodGet, "/api/schemas/dashboard", nil, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var response authoringSchemaResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	notes := strings.Join(response.Notes, "\n")
	require.Contains(t, notes, "options.tooltipPlacement?:auto|top|right|bottom|left", "authors must discover the inspector placement options")
	require.Contains(t, notes, "options.referenceLines?:[{value:number,label?:string(1..80),color?:six-digit hex}]", "authors must discover reference lines")
	require.Contains(t, notes, "options.timeAxis?:linear|calendar", "authors must discover the calendar axis")
	require.Contains(t, notes, "options.plotInsetLeft?:8..240", "authors must discover plot insets")
	require.Contains(t, notes, "options.tooltipMaxHeight?:160..800")
	require.Contains(t, string(response.Schema), `"tooltipMaxHeight"`)
	require.LessOrEqual(t, w.Body.Len(), maxSchemaResponseBytes)
}

// Every get_insights_schema kind must fit the 64 KiB response cap, which the MCP gateway also applies when it reads the
// body. Over the cap the service answers 500 and agents lose the contract, so this names the kind and the overflow.
// The dashboard kind is the largest; its headroom is logged so a growing note is noticed before it breaks.
func TestAuthoringSchemaResponsesFitTheCap(t *testing.T) {
	for _, kind := range []string{"dashboard", "widget", "saved_query", "plugin"} {
		schema, err := insightsschema.Document(kind)
		require.NoError(t, err)
		body, err := authoringSchemaBody(kind, schema)
		require.NoError(t, err)
		t.Logf("%s: %d bytes, %d below the %d-byte cap", kind, len(body), maxSchemaResponseBytes-len(body), maxSchemaResponseBytes)
		if len(body) > maxSchemaResponseBytes {
			t.Errorf("get_insights_schema kind=%s is %d bytes, %d over the %d-byte cap: the service would answer 500. Shorten its notes or examples, or move detail to the plugin kind.", kind, len(body), len(body)-maxSchemaResponseBytes, maxSchemaResponseBytes)
		}
	}
}

package insights

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Exercise the persisted dashboard, variable interpolation and native provider
// adapters. The two upstream responses are fixtures; no backend is contacted.
func TestProviderWorkerDashboardSaveReadAndQuery(t *testing.T) {
	const id = "provider-workers"
	starter, ok, err := findStarter(id)
	require.NoError(t, err)
	require.True(t, ok)
	summary, err := summarizeStarter(starter)
	require.NoError(t, err)
	require.Equal(t, []string{"metrics", "traces"}, summary.Providers)
	s, _ := testService(t, ProviderConfig{ID: "metrics-provider-id", Name: "Metrics", Type: "prometheus", URL: "http://metrics.test"}, ProviderConfig{ID: "traces-provider-id", Name: "Traces", Type: "tempo", URL: "http://tempo.test"})
	upstream := observeRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/api/search":
			query := r.URL.Query().Get("q")
			workerQuery := `{ resource.service.name = "paprika-node" && span.provider = "agent37" && span.node =~ ".*" }`
			platformQuery := `{ resource.service.name =~ "paprika|paprika-(web|api|operator|agent|satellite|repo-server|webhook|insights|observe)" }`
			if query != workerQuery && query != platformQuery {
				return nil, fmt.Errorf("incorrect trace filter %q", query)
			}
			body = `{"traces":[{"traceID":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","rootServiceName":"paprika-node","rootTraceName":"provider.exec","startTimeUnixNano":"1792972800000000000","durationMs":12}]}`
		case "/api/v1/query_range":
			query := r.URL.Query().Get("query")
			if strings.Contains(query, "{{") || (strings.Contains(query, "paprika_worker_") && !strings.Contains(query, `provider="agent37"`)) {
				return nil, fmt.Errorf("incorrect metric filter %q", query)
			}
			body = `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"node":"fixture"},"values":[[1792972800,"1"],[1792972812,"2"]]}]}}`
		default:
			return nil, fmt.Errorf("unexpected path %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	for _, entry := range s.providers.entries {
		entry.client.client.Transport = upstream
	}
	path := "/api/dashboards/" + id
	saved := request(t, s.Handler(), "PUT", path, starter.Document, map[string]string{"If-None-Match": "*"})
	require.Contains(t, []int{200, 201}, saved.Code, saved.Body.String())
	read := request(t, s.Handler(), "GET", path, nil, nil)
	require.Equal(t, 200, read.Code)
	result := readDashboardResult(t, request(t, s.Handler(), "POST", "/api/query-dashboard", []byte(`{"id":"provider-workers","variables":{"provider":"agent37"},`+dashboardQueryWindow+`}`), nil))
	require.Len(t, result.Widgets, summary.WidgetCount)
	require.Len(t, result.Signals, summary.WidgetCount)
	for _, signal := range result.Signals {
		require.True(t, len(signal.Series) > 0 || (signal.Traces != nil && signal.Traces.Returned > 0), "no data from signal %+v", signal)
	}
}

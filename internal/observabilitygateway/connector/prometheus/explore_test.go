package prometheus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
)

// newExploreServer returns an httptest server that routes each exploration
// API path to its canned response body, plus the last-request capture, so
// every kind can be exercised against one server without call-order
// coupling. A path absent from bodies answers 500.
func newExploreServer(t *testing.T, bodies map[string]string) (*httptest.Server, *requestCapture) {
	t.Helper()
	capture := &requestCapture{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capture.path = r.URL.Path
		capture.query = r.URL.Query()
		capture.auth = r.Header.Get("Authorization")
		body, ok := bodies[r.URL.Path]
		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":"unexpected path"}`)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	return server, capture
}

func TestExploreMetricNames(t *testing.T) {
	t.Parallel()

	server, capture := newExploreServer(t, map[string]string{
		"/api/v1/label/__name__/values": `{"status":"success","data":["up","go_goroutines","go_memstats_alloc_bytes","http_requests_total"]}`,
	})

	res, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind:   connector.ExploreMetricNames,
		Prefix: "go_",
		Limit:  1,
		Config: endpointConfig(t, server.URL),
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.JSONEq(t, `{"status":"success","data":["go_goroutines"],"truncated":true}`, string(res.Data))
	require.Equal(t, "/api/v1/label/__name__/values", capture.path)
	require.Equal(t, "2", capture.query.Get("limit"))
	require.Equal(t, `{__name__=~".*go_.*"}`, capture.query.Get("match[]"))
}

func TestExploreMetricNamesNoFilterPassesBackendDataThrough(t *testing.T) {
	t.Parallel()

	server, _ := newExploreServer(t, map[string]string{
		"/api/v1/label/__name__/values": `{"status":"success","data":["up","go_goroutines"]}`,
	})
	res, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind:   connector.ExploreMetricNames,
		Config: endpointConfig(t, server.URL),
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.JSONEq(t, `{"status":"success","data":["up","go_goroutines"]}`, string(res.Data))
}

func TestExploreLabelNamesGlobal(t *testing.T) {
	t.Parallel()

	server, capture := newExploreServer(t, map[string]string{
		"/api/v1/labels": `{"status":"success","data":["instance","job"]}`,
	})
	res, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind:   connector.ExploreLabelNames,
		Config: endpointConfig(t, server.URL),
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.JSONEq(t, `{"status":"success","data":["instance","job"]}`, string(res.Data))
	require.Equal(t, "/api/v1/labels", capture.path)
}

func TestExploreLabelNamesConstrainedToMetric(t *testing.T) {
	t.Parallel()

	server, capture := newExploreServer(t, map[string]string{
		"/api/v1/labels": `{"status":"success","data":["__name__","extra","instance","job"]}`,
	})
	res, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind:   connector.ExploreLabelNames,
		Metric: "up",
		Config: endpointConfig(t, server.URL),
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.JSONEq(t, `{"status":"success","data":["__name__","extra","instance","job"]}`, string(res.Data))
	require.Equal(t, "up", capture.query.Get("match[]"))
	require.Equal(t, "1001", capture.query.Get("limit"))
}

func TestExploreLabelValuesGlobal(t *testing.T) {
	t.Parallel()

	server, capture := newExploreServer(t, map[string]string{
		"/api/v1/label/job/values": `{"status":"success","data":["api","worker"]}`,
	})
	res, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind:   connector.ExploreLabelValues,
		Label:  "job",
		Config: endpointConfig(t, server.URL),
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.JSONEq(t, `{"status":"success","data":["api","worker"]}`, string(res.Data))
	require.Equal(t, "/api/v1/label/job/values", capture.path)
}

func TestExploreLabelValuesConstrainedToMetric(t *testing.T) {
	t.Parallel()

	server, capture := newExploreServer(t, map[string]string{
		"/api/v1/label/job/values": `{"status":"success","data":["api","worker"]}`,
	})
	res, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind:   connector.ExploreLabelValues,
		Label:  "job",
		Metric: "up",
		Config: endpointConfig(t, server.URL),
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.JSONEq(t, `{"status":"success","data":["api","worker"]}`, string(res.Data))
	require.Equal(t, "up", capture.query.Get("match[]"))
}

func TestDiscoveryLimitsPreserveBackendPartialWarnings(t *testing.T) {
	t.Parallel()
	server, capture := newExploreServer(t, map[string]string{
		"/api/v1/label/job/values": `{"status":"success","data":["api","worker"],"warnings":["store unavailable"],"infos":["partial data"]}`,
	})
	res, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{Kind: connector.ExploreLabelValues, Label: "job", Limit: 1, Config: endpointConfig(t, server.URL)})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.Equal(t, "2", capture.query.Get("limit"))
	require.JSONEq(t, `{"status":"success","data":["api"],"truncated":true,"warnings":["store unavailable"],"infos":["partial data"]}`, string(res.Data))
}

func TestExploreLabelValuesRequiresLabel(t *testing.T) {
	t.Parallel()

	res, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind: connector.ExploreLabelValues,
	})
	require.Error(t, err)
	require.True(t, errors.Is(err, connector.ErrUnsupported))
	require.Equal(t, connector.StateNotAvailable, res.State)
	require.NotEmpty(t, res.Reason)
}

func TestExploreMetricMetadata(t *testing.T) {
	t.Parallel()

	server, capture := newExploreServer(t, map[string]string{
		"/api/v1/metadata": `{"status":"success","data":{"http_requests_total":[{"type":"counter","help":"Total HTTP requests.","unit":""}]}}`,
	})
	res, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind:   connector.ExploreMetricMetadata,
		Metric: "http_requests_total",
		Config: endpointConfig(t, server.URL),
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.JSONEq(t, `{"status":"success","data":{"http_requests_total":[{"type":"counter","help":"Total HTTP requests.","unit":""}]}}`, string(res.Data))
	require.Equal(t, "http_requests_total", capture.query.Get("metric"))
}

func TestExploreMetricMetadataRequiresMetric(t *testing.T) {
	t.Parallel()

	res, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind: connector.ExploreMetricMetadata,
	})
	require.Error(t, err)
	require.True(t, errors.Is(err, connector.ErrUnsupported))
	require.Equal(t, connector.StateNotAvailable, res.State)
}

func TestExploreUnsupportedKind(t *testing.T) {
	t.Parallel()

	res, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind:   connector.ExploreTraceServices,
		Config: endpointConfig(t, "http://localhost:1"),
	})
	require.Error(t, err)
	require.True(t, errors.Is(err, connector.ErrUnsupported))
	require.Equal(t, connector.StateNotAvailable, res.State)
	require.Contains(t, res.Reason, "not served")
}

func TestExploreBackendErrorsBecomeStates(t *testing.T) {
	t.Parallel()

	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":"boom"}`)
	}))
	t.Cleanup(broken.Close)

	res, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind:   connector.ExploreMetricNames,
		Config: endpointConfig(t, broken.URL),
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateError, res.State)
	require.NotEmpty(t, res.Reason)

	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"unauthorized"}`)
	}))
	t.Cleanup(forbidden.Close)
	res, err = Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind:   connector.ExploreMetricNames,
		Config: endpointConfig(t, forbidden.URL),
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateForbidden, res.State)
}

func TestExploreBadConfigIsACallerError(t *testing.T) {
	t.Parallel()

	_, err := Prometheus{}.Explore(context.Background(), connector.ExploreRequest{
		Kind:   connector.ExploreMetricNames,
		Config: json.RawMessage(`{"endpoint":"not a url at all ://"}`),
	})
	require.Error(t, err)
}

func TestExploreRetriesWithoutLimitOnBadRequest(t *testing.T) {
	t.Parallel()

	start := time.Unix(1_700_000_000, 0)
	end := start.Add(time.Hour)
	cases := []struct {
		name     string
		req      connector.ExploreRequest
		wantJSON string
	}{
		{
			name:     "metric names",
			req:      connector.ExploreRequest{Kind: connector.ExploreMetricNames, Limit: 1},
			wantJSON: `{"status":"success","data":["up"],"truncated":true}`,
		},
		{
			name:     "label names",
			req:      connector.ExploreRequest{Kind: connector.ExploreLabelNames, Limit: 1},
			wantJSON: `{"status":"success","data":["instance"],"truncated":true}`,
		},
		{
			name:     "label values",
			req:      connector.ExploreRequest{Kind: connector.ExploreLabelValues, Label: "job", Limit: 1},
			wantJSON: `{"status":"success","data":["api"],"truncated":true}`,
		},
		{
			name:     "metric metadata strips limit and limit_per_metric",
			req:      connector.ExploreRequest{Kind: connector.ExploreMetricMetadata, Metric: "http_requests_total", Limit: 5},
			wantJSON: `{"status":"success","data":{"http_requests_total":[{"type":"counter","help":"Total HTTP requests.","unit":""}]}}`,
		},
		{
			name:     "metric series",
			req:      connector.ExploreRequest{Kind: connector.ExploreMetricSeries, Metric: "up", Range: connector.TimeRange{Start: start, End: end}, Limit: 1},
			wantJSON: `{"status":"success","data":[{"__name__":"up","instance":"a"}],"truncated":true}`,
		},
	}

	bodies := map[string]string{
		"/api/v1/label/__name__/values": `{"status":"success","data":["up","go_goroutines"]}`,
		"/api/v1/labels":                `{"status":"success","data":["instance","job"]}`,
		"/api/v1/label/job/values":      `{"status":"success","data":["api","worker"]}`,
		"/api/v1/metadata":              `{"status":"success","data":{"http_requests_total":[{"type":"counter","help":"Total HTTP requests.","unit":""}]}}`,
		"/api/v1/series":                `{"status":"success","data":[{"__name__":"up","instance":"a"},{"__name__":"up","instance":"b"}]}`,
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var attempts []bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hasLimit := r.URL.Query().Has("limit") || r.URL.Query().Has("limit_per_metric")
				attempts = append(attempts, hasLimit)
				w.Header().Set("Content-Type", "application/json")
				if hasLimit {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, `{"status":"error","errorType":"bad_data","error":"Unknown name \"limit\""}`)
					return
				}
				fmt.Fprint(w, bodies[r.URL.Path])
			}))
			t.Cleanup(server.Close)

			req := tc.req
			req.Config = endpointConfig(t, server.URL)
			res, err := Prometheus{}.Explore(context.Background(), req)
			require.NoError(t, err)
			require.Equal(t, connector.StateOK, res.State)
			require.JSONEq(t, tc.wantJSON, string(res.Data))
			require.Equal(t, []bool{true, false}, attempts)
		})
	}
}

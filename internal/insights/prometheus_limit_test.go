package insights

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestDirectPrometheusQueryLimitFallback(t *testing.T) {
	for _, tc := range []struct {
		name          string
		count         int
		rejectLimit   bool
		wantCalls     int
		wantSeries    int
		wantTruncated bool
		wantReason    string
	}{
		{"supported accepts limit", 2, false, 1, 2, false, ""},
		{"gmp below bound", 2, true, 2, 2, false, ""},
		{"gmp exact bound", maxSeries, true, 2, maxSeries, false, ""},
		{"gmp overflow still enforces row_limit", maxSeries + 1, true, 2, maxSeries, true, truncationRowLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var limits []string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				limit := r.URL.Query().Get("limit")
				limits = append(limits, limit)
				if tc.rejectLimit && r.URL.Query().Has("limit") {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"status":"error","errorType":"bad_data","error":"invalid argument: INVALID_ARGUMENT: Unknown name \"limit\""}`))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(promBody(t, tc.count, nil, false))
			}))
			defer upstream.Close()

			s, _ := testService(t, ProviderConfig{ID: "prom", Name: "Metrics", Type: "prometheus", URL: upstream.URL})
			w := request(t, s.Handler(), http.MethodPost, "/api/query", []byte(`{"providerId":"prom","kind":"metrics","query":"up","start":1700000000,"end":1700000600,"step":60}`), nil)
			if w.Code != http.StatusOK {
				t.Fatalf("query: %d %s", w.Code, w.Body)
			}
			var result QueryResult
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if len(result.Series) != tc.wantSeries || result.Truncated != tc.wantTruncated {
				t.Fatalf("series=%d truncated=%v, want series=%d truncated=%v", len(result.Series), result.Truncated, tc.wantSeries, tc.wantTruncated)
			}
			if tc.wantReason != "" {
				if result.Truncation == nil || result.Truncation.Reason != tc.wantReason || result.Truncation.Limit != maxSeries || result.Truncation.Unit != "series" {
					t.Fatalf("truncation=%+v, want reason=%s limit=%d unit=series", result.Truncation, tc.wantReason, maxSeries)
				}
			} else if result.Truncation != nil {
				t.Fatalf("truncation=%+v, want nil", result.Truncation)
			}
			if len(limits) != tc.wantCalls {
				t.Fatalf("calls=%d (%v), want %d", len(limits), limits, tc.wantCalls)
			}
			if limits[0] != strconv.Itoa(maxSeries+1) {
				t.Fatalf("first limit = %q, want %d", limits[0], maxSeries+1)
			}
			if tc.rejectLimit && limits[1] != "" {
				t.Fatalf("retry limit = %q, want omitted", limits[1])
			}
		})
	}
}

func TestDirectPrometheusQuerySyntaxErrorStillFails(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"status":"error","errorType":"bad_data","error":"parse error"}`))
	}))
	defer upstream.Close()

	p, err := newProvider(&ProviderConfig{ID: "prom", Name: "Metrics", Type: "prometheus", URL: upstream.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.query(context.Background(), &Query{ProviderID: "prom", Kind: "metrics", Query: "up(", Start: 1700000000, End: 1700000600, Step: 60})
	if err == nil {
		t.Fatal("expected error for invalid PromQL")
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (initial + one fallback without limit)", calls)
	}
	if failure := classifyQueryFailure(err); failure.Code != "invalid_query" {
		t.Fatalf("classified = %+v, want invalid_query", failure)
	}
}

func TestDirectPrometheusUnauthorizedDoesNotRetryWithoutLimit(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	s, _ := testService(t, ProviderConfig{ID: "prom", Name: "Metrics", Type: "prometheus", URL: upstream.URL})
	w := request(t, s.Handler(), http.MethodPost, "/api/query", []byte(`{"providerId":"prom","kind":"metrics","query":"up","start":1700000000,"end":1700000600,"step":60}`), nil)
	if w.Code != http.StatusBadGateway || calls != 1 {
		t.Fatalf("status=%d calls=%d, want 502 and 1 call", w.Code, calls)
	}
}

func newGMPMetadataTestServer(t *testing.T, seen map[string][]bool) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen[r.URL.Path] = append(seen[r.URL.Path], r.URL.Query().Has("limit"))
		if r.URL.Query().Has("limit") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"status":"error","errorType":"bad_data","error":"Unknown name \"limit\""}`))
			return
		}
		writeGMPMetadataFixture(w, r.URL.Path)
	}))
	t.Cleanup(server.Close)
	return server
}

func writeGMPMetadataFixture(w http.ResponseWriter, path string) {
	w.Header().Set("Content-Type", "application/json")
	switch path {
	case "/api/v1/label/__name__/values":
		values := make([]string, maxMetadataValues+2)
		for i := range values {
			values[i] = fmt.Sprintf("metric_%04d", i)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": values})
	case "/api/v1/labels":
		_, _ = w.Write([]byte(`{"status":"success","data":["__name__","job","namespace"]}`))
	case "/api/v1/label/job/values":
		_, _ = w.Write([]byte(`{"status":"success","data":["api","worker"]}`))
	case "/api/v1/metadata":
		_, _ = w.Write([]byte(`{"status":"success","data":{"http_requests":[{"type":"counter","help":"Total HTTP requests.","unit":""}]}}`))
	case "/api/v1/series":
		rows := make([]map[string]string, maxMetricSeries+2)
		for i := range rows {
			rows[i] = map[string]string{"__name__": "http_requests_total", "instance": fmt.Sprintf("pod-%04d", i)}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": rows})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestDirectPrometheusMetadataAndSeriesLimitFallback(t *testing.T) {
	seen := make(map[string][]bool)
	upstream := newGMPMetadataTestServer(t, seen)
	p, err := newProvider(&ProviderConfig{ID: "prom", Name: "Metrics", Type: "prometheus", URL: upstream.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	cases := []struct {
		name  string
		path  string
		query metadataQuery
		check func(t *testing.T, res MetadataResult)
	}{
		{
			name: "metrics", path: "/api/v1/label/__name__/values", query: metadataQuery{Kind: "metrics"},
			check: func(t *testing.T, res MetadataResult) {
				if len(res.Values) != maxMetadataValues || !res.Truncated {
					t.Fatalf("metrics metadata = len %d truncated %v, want %d/true", len(res.Values), res.Truncated, maxMetadataValues)
				}
			},
		},
		{
			name: "labels", path: "/api/v1/labels", query: metadataQuery{Kind: "labels"},
			check: func(t *testing.T, res MetadataResult) {
				if len(res.Values) != 3 {
					t.Fatalf("labels metadata = %v, want 3 labels", res.Values)
				}
			},
		},
		{
			name: "label values", path: "/api/v1/label/job/values", query: metadataQuery{Kind: "values", Label: "job"},
			check: func(t *testing.T, res MetadataResult) {
				if len(res.Values) != 2 {
					t.Fatalf("label values = %v, want 2 values", res.Values)
				}
			},
		},
		{
			name: "metric metadata", path: "/api/v1/metadata", query: metadataQuery{Kind: "metric_metadata", Metric: "http_requests_total"},
			check: func(t *testing.T, res MetadataResult) {
				if res.MetricInfo == nil || res.MetricInfo.Type != "counter" {
					t.Fatalf("metric_metadata = %+v, want counter", res.MetricInfo)
				}
			},
		},
		{
			name: "series", path: "/api/v1/series", query: metadataQuery{Kind: "series", Metric: "http_requests_total"},
			check: func(t *testing.T, res MetadataResult) {
				if res.Series == nil || res.Series.Count != maxMetricSeries || !res.Series.Truncated {
					t.Fatalf("series metadata = %+v, want count=%d truncated=true", res.Series, maxMetricSeries)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := p.metadata(ctx, &tc.query)
			if err != nil {
				t.Fatalf("%s metadata: %v", tc.name, err)
			}
			tc.check(t, res)
			got := seen[tc.path]
			if len(got) != 2 || !got[0] || got[1] {
				t.Fatalf("%s limit attempts = %v, want [true false]", tc.path, got)
			}
		})
	}
}

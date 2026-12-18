package insights

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/dataframe"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
)

func TestUniversalGatewayProviderMetadataBridge(t *testing.T) {
	t.Parallel()

	lokiRef := "prod/loki-logs"
	cwRef := "prod/aws-cw-logs"
	gcpRef := "prod/gcp-monitoring"
	lokiID := observeProviderID(lokiRef)
	cwID := observeProviderID(cwRef)
	gcpID := observeProviderID(gcpRef)

	var seenExplore []observeRESTExplore

	s := newWorkbenchTestServer(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case observeRESTProvidersPath:
			body, _ := json.Marshal(map[string]any{
				"providers": []map[string]any{
					{"name": lokiRef, "namespace": "prod", "type": connector.ProviderLoki, "state": "OK"},
					{"name": cwRef, "namespace": "prod", "type": "aws-cloudwatch-logs", "state": "OK"},
					{"name": gcpRef, "namespace": "prod", "type": "gcp-cloud-monitoring", "state": "OK"},
				},
			})
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{"Content-Type": {"application/json"}}}, nil

		case observeRESTExplorePath:
			var req observeRESTExplore
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			seenExplore = append(seenExplore, req)
			var data any
			switch {
			case req.Provider == lokiRef && req.Kind == "label_names":
				data = map[string]any{"status": "success", "data": []string{"service", "level", "namespace"}}
			case req.Provider == lokiRef && req.Kind == "label_values":
				data = map[string]any{"status": "success", "data": []string{"api", "worker"}}
			case req.Provider == cwRef && req.Kind == "metric_names":
				data = map[string]any{"status": "success", "data": []string{"5xxErrors", "AuthFailures"}}
			case req.Provider == gcpRef && req.Kind == "metric_metadata":
				data = map[string]any{
					"type":        "compute.googleapis.com/instance/cpu/utilization",
					"metricKind":  "GAUGE",
					"valueType":   "DOUBLE",
					"unit":        "10^2.%",
					"description": "Fractional CPU utilization.",
				}
			default:
				data = map[string]any{"status": "success", "data": []string{}}
			}
			payload, _ := json.Marshal(map[string]any{"state": "OK", "data": data})
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload)), Header: http.Header{"Content-Type": {"application/json"}}}, nil
		}
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewReader(nil))}, nil
	})

	headers := map[string]string{observeTokenHeader: "caller-token-bob"}

	// 1. Loki label names & values bridge cleanly through /observe/api/explore.
	rec := request(t, s.Handler(), http.MethodGet, "/api/providers/"+lokiID+"/metadata?kind=labels", nil, headers)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var labelsResp MetadataResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &labelsResp))
	require.Equal(t, []string{"level", "namespace", "service"}, labelsResp.Values)

	rec = request(t, s.Handler(), http.MethodGet, "/api/providers/"+lokiID+"/metadata?kind=values&label=service", nil, headers)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var valsResp MetadataResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &valsResp))
	require.Equal(t, []string{"api", "worker"}, valsResp.Values)

	// 2. AWS CloudWatch Logs metric filter names bridge cleanly.
	rec = request(t, s.Handler(), http.MethodGet, "/api/providers/"+cwID+"/metadata?kind=metrics", nil, headers)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var cwResp MetadataResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cwResp))
	require.Equal(t, []string{"5xxErrors", "AuthFailures"}, cwResp.Values)

	// 3. GCP Cloud Monitoring metric descriptor maps into MetricInfo.
	rec = request(t, s.Handler(), http.MethodGet, "/api/providers/"+gcpID+"/metadata?kind=metric_metadata&metric=compute.googleapis.com/instance/cpu/utilization", nil, headers)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var gcpResp MetadataResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &gcpResp))
	require.NotNil(t, gcpResp.MetricInfo)
	require.Equal(t, "gauge", gcpResp.MetricInfo.Type)
	require.Equal(t, "Fractional CPU utilization.", gcpResp.MetricInfo.Help)
	require.Len(t, seenExplore, 4)
}

func TestLogsQueryAndProfilesCompareHTTP(t *testing.T) {
	t.Parallel()

	lokiRef := "prod/loki-main"
	pyroRef := "prod/pyroscope-main"
	pyroID := observeProviderID(pyroRef)

	sampleProfileFrame := func(samples int64, buildID string) map[string]any {
		return map[string]any{
			"columns": []map[string]any{
				{"key": "call_path", "type": "string"},
				{"key": "exclusive_samples", "type": "number"},
				{"key": "profile_type", "type": "string"},
				{"key": "unit", "type": "string"},
				{"key": "sample_rate_hz", "type": "number"},
				{"key": "build_id", "type": "string"},
			},
			"rows": [][]any{
				{"main;http.Serve;handleOrder", samples, "cpu", "samples", 100, buildID},
			},
		}
	}

	s := newWorkbenchTestServer(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case observeRESTProvidersPath:
			body, _ := json.Marshal(map[string]any{
				"providers": []map[string]any{
					{"name": lokiRef, "namespace": "prod", "type": connector.ProviderLoki, "state": "OK"},
					{"name": pyroRef, "namespace": "prod", "type": "pyroscope", "state": "OK"},
				},
			})
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{"Content-Type": {"application/json"}}}, nil

		case observeRESTQueryPath:
			var req observeRESTQuery
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			if req.Signal == "logs" {
				payload, _ := json.Marshal(map[string]any{
					"state": "OK",
					"data": map[string]any{
						"status": "success",
						"data": map[string]any{
							"resultType": "streams",
							"result": []map[string]any{
								{
									"stream": map[string]string{"service": "api", "level": "error"},
									"values": [][2]string{
										{"1794390420485000000", `{"msg":"db timeout","trace_id":"7f9a2e6d6b0a4c1188a0b2c3d4e5f601"}`},
									},
								},
							},
						},
					},
				})
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload)), Header: http.Header{"Content-Type": {"application/json"}}}, nil
			}
			frame := sampleProfileFrame(200, "v1.0.0")
			if req.Query == `process_cpu{cohort="canary"}` {
				frame = sampleProfileFrame(350, "v1.1.0-canary")
			}
			payload, _ := json.Marshal(map[string]any{"state": "OK", "data": frame})
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload)), Header: http.Header{"Content-Type": {"application/json"}}}, nil
		}
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewReader(nil))}, nil
	})

	headers := map[string]string{observeTokenHeader: "caller-token-carol"}

	// 1. POST /api/logs/query auto-resolves authorized Loki provider and returns normalized LogEntry items.
	startMs := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC).UnixMilli()
	logBody, _ := json.Marshal(logQueryHTTPRequest{
		Query:   `{service="api", level="error"}`,
		StartMs: startMs,
		EndMs:   startMs + 3600_000,
		Limit:   50,
	})
	logRec := request(t, s.Handler(), http.MethodPost, "/api/logs/query", logBody, headers)
	require.Equal(t, http.StatusOK, logRec.Code, logRec.Body.String())
	var logResp logQueryHTTPResponse
	require.NoError(t, json.Unmarshal(logRec.Body.Bytes(), &logResp))
	require.Len(t, logResp.Entries, 1)
	require.Equal(t, "error", logResp.Entries[0].Level)
	require.Equal(t, "api", logResp.Entries[0].Service)
	require.Equal(t, "db timeout", logResp.Entries[0].Message)

	// 2. POST /api/profiles/compare executes live authorized Pyroscope control vs canary comparison.
	profBody, _ := json.Marshal(profileCompareHTTPRequest{
		ProviderID:      pyroID,
		Service:         "api",
		ControlSelector: `process_cpu{cohort="control"}`,
		CanarySelector:  `process_cpu{cohort="canary"}`,
		RangeStartISO:   "2026-12-15T10:00:00Z",
		RangeEndISO:     "2026-12-15T10:15:00Z",
	})
	profRec := request(t, s.Handler(), http.MethodPost, "/api/profiles/compare", profBody, headers)
	require.Equal(t, http.StatusOK, profRec.Code, profRec.Body.String())
	var profResp profileCompareHTTPResponse
	require.NoError(t, json.Unmarshal(profRec.Body.Bytes(), &profResp))
	require.True(t, profResp.Summary.Compatible)
	require.Equal(t, int64(200), profResp.Summary.ControlExclusiveSamples)
	require.Equal(t, int64(350), profResp.Summary.CanaryExclusiveSamples)
	require.Equal(t, int64(150), profResp.Summary.DeltaExclusiveSamples)
	require.NotNil(t, profResp.Summary.RelativeChangePercent)
	require.InDelta(t, 75.0, *profResp.Summary.RelativeChangePercent, 0.01)

	// 3. POST /api/profiles/compare also supports direct dataframe.Frame normalization without a gateway.
	directBody, _ := json.Marshal(profileCompareHTTPRequest{
		Service: "checkout",
		ControlFrame: &dataframe.Frame{
			Columns: []dataframe.Column{
				{Key: "call_path", Type: "string"},
				{Key: "exclusive_samples", Type: "number"},
			},
			Rows: [][]any{{"main;encode", float64(100)}},
		},
		CanaryFrame: &dataframe.Frame{
			Columns: []dataframe.Column{
				{Key: "call_path", Type: "string"},
				{Key: "exclusive_samples", Type: "number"},
			},
			Rows: [][]any{{"main;encode", float64(140)}},
		},
	})
	directRec := request(t, s.Handler(), http.MethodPost, "/api/profiles/compare", directBody, nil)
	require.Equal(t, http.StatusOK, directRec.Code, directRec.Body.String())
	var directResp profileCompareHTTPResponse
	require.NoError(t, json.Unmarshal(directRec.Body.Bytes(), &directResp))
	require.Equal(t, int64(40), directResp.Summary.DeltaExclusiveSamples)
}

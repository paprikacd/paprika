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

type wbRoundTripFunc func(*http.Request) (*http.Response, error)

func (f wbRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newWorkbenchTestServer(t *testing.T, rt wbRoundTripFunc) *Server {
	t.Helper()
	store, err := OpenStore(t.TempDir())
	require.NoError(t, err)
	s, err := NewServer(Config{
		ObservabilityURL: "https://observe-gateway.internal.test",
		InsecureDev:      true,
	}, store)
	require.NoError(t, err)
	if rt != nil {
		s.observe.client.Transport = rt
	}
	return s
}

func TestGatewayMetricMetadataAndRelatedLogsRoutes(t *testing.T) {
	t.Parallel()

	lokiRef := "prod/loki-main"
	promRef := "prod/prom-main"
	lokiID := observeProviderID(lokiRef)
	promID := observeProviderID(promRef)

	var seenExploreKind, seenExploreMetric string
	var seenLogSignal, seenLogQuery string

	s := newWorkbenchTestServer(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case observeRESTProvidersPath:
			body, _ := json.Marshal(map[string]any{
				"providers": []map[string]any{
					{"name": promRef, "namespace": "prod", "type": connector.ProviderPrometheus, "state": "OK"},
					{"name": lokiRef, "namespace": "prod", "type": connector.ProviderLoki, "state": "OK"},
				},
			})
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{"Content-Type": {"application/json"}}}, nil

		case observeRESTExplorePath:
			var req observeRESTExplore
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			seenExploreKind = req.Kind
			seenExploreMetric = req.Metric
			payload, _ := json.Marshal(map[string]any{
				"state": "OK",
				"data": map[string]any{
					"status": "success",
					"data": map[string]any{
						"http_server_request_duration_seconds": []map[string]string{
							{"type": "histogram", "unit": "seconds", "help": "HTTP request latency."},
						},
					},
				},
			})
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload)), Header: http.Header{"Content-Type": {"application/json"}}}, nil

		case observeRESTQueryPath:
			var req observeRESTQuery
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			seenLogSignal = req.Signal
			seenLogQuery = req.Query
			tsNs := "1794390420485000000"
			payload, _ := json.Marshal(map[string]any{
				"state": "OK",
				"data": map[string]any{
					"status": "success",
					"data": map[string]any{
						"resultType": "streams",
						"result": []map[string]any{
							{
								"stream": map[string]string{"service": "payment-gateway", "level": "error"},
								"values": [][2]string{
									{tsNs, `{"msg":"upstream timeout","trace_id":"7f9a2e6d6b0a4c1188a0b2c3d4e5f601","span_id":"a1b2c3d4e5f60708"}`},
								},
							},
						},
					},
				},
			})
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload)), Header: http.Header{"Content-Type": {"application/json"}}}, nil
		}
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewReader(nil))}, nil
	})

	headers := map[string]string{observeTokenHeader: "caller-token-alice"}

	// 1. Shared Prometheus metric_metadata routes cleanly through gateway /observe/api/explore!
	metaRec := request(t, s.Handler(), http.MethodGet, "/api/providers/"+promID+"/metadata?kind=metric_metadata&metric=http_server_request_duration_seconds_bucket", nil, headers)
	require.Equal(t, http.StatusOK, metaRec.Code, metaRec.Body.String())
	require.Equal(t, "metric_metadata", seenExploreKind)
	require.Equal(t, "http_server_request_duration_seconds", seenExploreMetric)
	var metaResp MetadataResult
	require.NoError(t, json.Unmarshal(metaRec.Body.Bytes(), &metaResp))
	require.NotNil(t, metaResp.MetricInfo)
	require.Equal(t, "histogram", metaResp.MetricInfo.Type)
	require.Equal(t, "seconds", metaResp.MetricInfo.Unit)

	// 2. Correlated logs route through gateway Loki and normalize into a validated dataframe.Frame!
	startMs := time.Date(2026, 11, 11, 9, 46, 0, 0, time.UTC).UnixMilli()
	logBody, _ := json.Marshal(RelatedLogQuery{
		ProviderID: lokiID,
		TraceID:    "7f9a2e6d6b0a4c1188a0b2c3d4e5f601",
		SpanID:     "a1b2c3d4e5f60708",
		Service:    "payment-gateway",
		Mode:       CorrelationExactID,
		StartMs:    startMs,
		EndMs:      startMs + 120_000,
		Limit:      25,
	})
	logRec := request(t, s.Handler(), http.MethodPost, "/api/related-logs", logBody, headers)
	require.Equal(t, http.StatusOK, logRec.Code, logRec.Body.String())
	require.Equal(t, "logs", seenLogSignal)
	require.Contains(t, seenLogQuery, `service="payment-gateway"`)
	require.Contains(t, seenLogQuery, `7f9a2e6d6b0a4c1188a0b2c3d4e5f601`)
	var logResp QueryResult
	require.NoError(t, json.Unmarshal(logRec.Body.Bytes(), &logResp))
	require.NotNil(t, logResp.Records)
	require.NoError(t, dataframe.Validate(logResp.Records))
	require.Len(t, logResp.Records.Rows, 1)
	require.Equal(t, "upstream timeout", logResp.Records.Rows[0][3])
}

func TestWorkbenchHTTPRoutes_RuleDryRunSyntheticJourneysAndCostAllocation(t *testing.T) {
	t.Parallel()
	s := newWorkbenchTestServer(t, nil)

	// 1. POST /api/rule-dryrun
	dryRunBody, _ := json.Marshal(ruleDryRunHTTPRequest{
		Spec: RuleDryRunSpec{
			RuleRevision: "r1", QueryRevision: "q1", InputIdentity: "in1",
			MetricLabel: "error ratio", Unit: "%", Operator: RuleOpGT, Threshold: 1,
			CadenceSeconds: 60, HoldSeconds: 120,
		},
		CandidateSpec: &RuleDryRunSpec{
			RuleRevision: "r2", QueryRevision: "q1", InputIdentity: "in1",
			MetricLabel: "error ratio", Unit: "%", Operator: RuleOpGT, Threshold: 1,
			CadenceSeconds: 60, HoldSeconds: 60,
		},
		Observations: f11FixtureObservations(),
	})
	drRec := request(t, s.Handler(), http.MethodPost, "/api/rule-dryrun", dryRunBody, nil)
	require.Equal(t, http.StatusOK, drRec.Code, drRec.Body.String())
	var drResp ruleDryRunHTTPResponse
	require.NoError(t, json.Unmarshal(drRec.Body.Bytes(), &drResp))
	require.Equal(t, 1, drResp.Receipt.TotalFiringEpisodes)
	require.Len(t, drResp.Diff.ChangedSteps, 1)

	// 2. POST /api/synthetic-journeys/summarize
	start := time.Date(2026, 11, 11, 9, 45, 0, 0, time.UTC)
	sjBody, _ := json.Marshal(syntheticJourneyHTTPRequest{
		Runs: []RecordedJourneyRun{{
			RunID: "frk-001", JourneyID: "checkout", JourneyVersion: "v3.2",
			RunnerVersion: "k6", BrowserVersion: "chromium", AssertionRevision: "a1",
			Location: "Frankfurt", StartTime: start, EndTime: start.Add(1700 * time.Millisecond),
			Outcome: JourneyOutcomePassed, ElapsedMs: 1700,
			Steps: []JourneyStepRecord{
				{Order: 1, Name: "Search", Status: JourneyStepPassed, DurationMs: i64(180)},
				{Order: 2, Name: "Select", Status: JourneyStepPassed, DurationMs: i64(240)},
				{Order: 3, Name: "Review", Status: JourneyStepPassed, DurationMs: i64(310)},
				{Order: 4, Name: "Payment", Status: JourneyStepPassed, DurationMs: i64(780)},
				{Order: 5, Name: "Confirmation", Status: JourneyStepPassed, DurationMs: i64(190)},
			},
		}},
		ScheduleManifest: &JourneyScheduleManifest{ScheduleID: "s1", ExpectedByLocation: map[string]int{"Frankfurt": 2}},
		LocationOrder:    []string{"Frankfurt"},
	})
	sjRec := request(t, s.Handler(), http.MethodPost, "/api/synthetic-journeys/summarize", sjBody, nil)
	require.Equal(t, http.StatusOK, sjRec.Code, sjRec.Body.String())
	var sjResp syntheticJourneyHTTPResponse
	require.NoError(t, json.Unmarshal(sjRec.Body.Bytes(), &sjResp))
	require.Equal(t, 1, sjResp.Summary.PassedRuns)
	require.Equal(t, 1, *sjResp.Summary.MissingRuns)

	// 3. POST /api/cost-allocation/evaluate directly from a gateway OpenCost dataframe.Frame
	ocFrame := &dataframe.Frame{
		Columns: []dataframe.Column{
			{Key: "cohort", Type: "string"},
			{Key: "category", Type: "string"},
			{Key: "amount", Type: "number"},
			{Key: "currency", Type: "string"},
			{Key: "interval_hours", Type: "number"},
			{Key: "basis", Type: "string"},
			{Key: "allocation_rule", Type: "string"},
		},
		Rows: [][]any{
			{"control", "Compute", 76.0, "AUD", 24.0, "list_price_allocation", "cpu+ram"},
			{"canary", "Compute", 84.0, "AUD", 24.0, "list_price_allocation", "cpu+ram"},
			{"unallocated", "Compute", 20.0, "AUD", 24.0, "list_price_allocation", "idle"},
			{"control", "Database", 26.0, "AUD", 24.0, "list_price_allocation", "db"},
			{"canary", "Database", 30.0, "AUD", 24.0, "list_price_allocation", "db"},
			{"unallocated", "Database", 16.0, "AUD", 24.0, "list_price_allocation", "db"},
			{"control", "Network", 12.0, "AUD", 24.0, "list_price_allocation", "net"},
			{"canary", "Network", 12.0, "AUD", 24.0, "list_price_allocation", "net"},
			{"unallocated", "Network", 6.0, "AUD", 24.0, "list_price_allocation", "net"},
			{"control", "Observability", 6.0, "AUD", 24.0, "list_price_allocation", "obs"},
			{"canary", "Observability", 6.0, "AUD", 24.0, "list_price_allocation", "obs"},
			{"unallocated", "Observability", 6.0, "AUD", 24.0, "list_price_allocation", "obs"},
		},
	}
	costBody, _ := json.Marshal(costAllocationHTTPRequest{
		OpenCostFrame: ocFrame,
		Outcomes: CostOutcomePopulations{
			ControlAttempts: i64(100000), CanaryAttempts: i64(100000),
			ControlCompletions: i64(99600), CanaryCompletions: i64(93800),
			WindowCompatible: true,
		},
	})
	costRec := request(t, s.Handler(), http.MethodPost, "/api/cost-allocation/evaluate", costBody, nil)
	require.Equal(t, http.StatusOK, costRec.Code, costRec.Body.String())
	var ledger IntervalCostAllocationLedger
	require.NoError(t, json.Unmarshal(costRec.Body.Bytes(), &ledger))
	require.Equal(t, 300.0, ledger.GrandTotal)
	require.Equal(t, 48.0, ledger.UnallocatedTotal)
	require.InDelta(t, 16.8017, *ledger.Per1000Completions.IncreasePercent, 1e-4)
}

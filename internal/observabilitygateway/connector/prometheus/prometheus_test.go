package prometheus

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
)

// requestCapture records what the test server saw from the last request.
type requestCapture struct {
	path  string
	query url.Values
	auth  string
}

// newTestServer returns an httptest server that records the last request
// and replies with the given status and body.
func newTestServer(t *testing.T, status int, body string) (*httptest.Server, *requestCapture) {
	t.Helper()
	capture := &requestCapture{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capture.path = r.URL.Path
		capture.query = r.URL.Query()
		capture.auth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	return server, capture
}

func endpointConfig(t *testing.T, endpoint string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"endpoint": endpoint})
	require.NoError(t, err)
	return raw
}

func TestQueryRange(t *testing.T) {
	t.Parallel()
	server, capture := newTestServer(t, http.StatusOK, `{"status":"success","data":{"result":[]}}`)

	start := time.Unix(1_700_000_000, 0)
	end := start.Add(5000 * time.Second)
	res, err := New().Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalMetrics,
		Query:  "up",
		Range:  connector.TimeRange{Start: start, End: end},
		Config: endpointConfig(t, server.URL),
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.JSONEq(t, `{"status":"success","data":{"result":[]}}`, string(res.Data))

	require.Equal(t, "/api/v1/query_range", capture.path)
	require.Equal(t, "up", capture.query.Get("query"))
	require.Equal(t, strconv.FormatInt(start.Unix(), 10), capture.query.Get("start"))
	require.Equal(t, strconv.FormatInt(end.Unix(), 10), capture.query.Get("end"))
	// 5000 s over 300 points is about 16.7 s, which the policy snaps to 15 s.
	require.Equal(t, "15", capture.query.Get("step"))
	require.Equal(t, "100", capture.query.Get("limit"))
}

func TestQueryRangeRejectsExplosiveStepBeforeNetwork(t *testing.T) {
	t.Parallel()
	start := time.Unix(1700000000, 0)
	res, err := New().Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalMetrics, Query: "up",
		Range:  connector.TimeRange{Start: start, End: start.Add(time.Hour)},
		Step:   time.Nanosecond,
		Config: endpointConfig(t, "http://localhost:1"),
	})
	require.ErrorIs(t, err, connector.ErrUnsupported)
	require.Equal(t, connector.StateNotAvailable, res.State)
	require.Contains(t, res.Reason, "11000 points")
}

func TestQueryLimitClampsBeforeProviderRequest(t *testing.T) {
	t.Parallel()
	server, capture := newTestServer(t, http.StatusOK, `{"data":[]}`)
	_, err := New().Query(context.Background(), connector.QueryRequest{Signal: connector.SignalMetrics, Query: "up", Limit: 9000, Config: endpointConfig(t, server.URL)})
	require.NoError(t, err)
	require.Equal(t, "1000", capture.query.Get("limit"))
}

func TestQueryInstant(t *testing.T) {
	t.Parallel()
	server, capture := newTestServer(t, http.StatusOK, `{"data":"instant"}`)
	config := endpointConfig(t, server.URL)

	// No range at all: instant query with no evaluation time.
	res, err := New().Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalMetrics,
		Query:  "up",
		Config: config,
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.Equal(t, "/api/v1/query", capture.path)
	require.Equal(t, "up", capture.query.Get("query"))
	require.Empty(t, capture.query.Get("time"))
	require.Empty(t, capture.query.Get("start"))

	// End without Start: instant query evaluated at End.
	end := time.Unix(1_700_000_000, 0)
	_, err = New().Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalMetrics,
		Query:  "up",
		Range:  connector.TimeRange{End: end},
		Config: config,
	})
	require.NoError(t, err)
	require.Equal(t, "/api/v1/query", capture.path)
	require.Equal(t, strconv.FormatInt(end.Unix(), 10), capture.query.Get("time"))
}

func TestRangeStepClamping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		span time.Duration
		want string
	}{
		{name: "below minimum", span: 5 * time.Second, want: "10"},
		{name: "at minimum", span: 2500 * time.Second, want: "10"},
		{name: "proportional", span: 10000 * time.Second, want: "30"},
		{name: "snaps to a ladder rung", span: 3875 * time.Second, want: "15"},
		{name: "at maximum", span: 250 * time.Hour, want: "3600"},
		{name: "above maximum", span: 500 * time.Hour, want: "3600"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server, capture := newTestServer(t, http.StatusOK, `{"data":[]}`)
			start := time.Unix(1_700_000_000, 0)

			_, err := New().Query(context.Background(), connector.QueryRequest{
				Signal: connector.SignalMetrics,
				Query:  "up",
				Range:  connector.TimeRange{Start: start, End: start.Add(tt.span)},
				Config: endpointConfig(t, server.URL),
			})
			require.NoError(t, err)
			require.Equal(t, tt.want, capture.query.Get("step"))
		})
	}
}

func TestUnsupportedSignalAndEmptyQuery(t *testing.T) {
	t.Parallel()
	server, _ := newTestServer(t, http.StatusOK, `{"data":[]}`)
	config := endpointConfig(t, server.URL)

	res, err := New().Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalLogs,
		Query:  "up",
		Config: config,
	})
	require.ErrorIs(t, err, connector.ErrUnsupported)
	require.Equal(t, connector.StateNotAvailable, res.State)
	require.Equal(t, "prometheus connector supplies metrics only", res.Reason)

	res, err = New().Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalMetrics,
		Config: config,
	})
	require.ErrorIs(t, err, connector.ErrUnsupported)
	require.Equal(t, connector.StateNotAvailable, res.State)
	require.Equal(t, "a PromQL query expression is required", res.Reason)
}

func TestBackendErrorsBecomeStates(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		status int
		state  connector.State
	}{
		{name: "unauthorized", status: http.StatusUnauthorized, state: connector.StateForbidden},
		{name: "forbidden", status: http.StatusForbidden, state: connector.StateForbidden},
		{name: "not found", status: http.StatusNotFound, state: connector.StateNotAvailable},
		{name: "server error", status: http.StatusInternalServerError, state: connector.StateError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server, _ := newTestServer(t, tt.status, `{"error":"detail never surfaces"}`)

			res, err := New().Query(context.Background(), connector.QueryRequest{
				Signal: connector.SignalMetrics,
				Query:  "up",
				Config: endpointConfig(t, server.URL),
			})
			require.NoError(t, err)
			require.Equal(t, tt.state, res.State)
			require.NotEmpty(t, res.Reason)
			require.NotContains(t, res.Reason, server.URL)
			require.Nil(t, res.Data)
		})
	}
}

func TestBadConfigIsACallerError(t *testing.T) {
	t.Parallel()
	_, err := New().Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalMetrics,
		Query:  "up",
		Config: json.RawMessage(`{}`),
	})
	require.ErrorIs(t, err, connector.ErrNotConfigured)
}

func TestCredentialsSelectAuthHeader(t *testing.T) {
	t.Parallel()
	server, capture := newTestServer(t, http.StatusOK, `{"data":[]}`)
	req := connector.QueryRequest{
		Signal: connector.SignalMetrics,
		Query:  "up",
		Config: endpointConfig(t, server.URL),
	}

	_, err := New().Query(context.Background(), req)
	require.NoError(t, err)
	require.Empty(t, capture.auth)

	req.Credentials = []byte("alice:s3cret")
	_, err = New().Query(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("alice:s3cret")), capture.auth)

	req.Credentials = []byte("token-abc")
	_, err = New().Query(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, "Bearer token-abc", capture.auth)
}

func TestQueryRangeStepOverride(t *testing.T) {
	t.Parallel()
	server, capture := newTestServer(t, http.StatusOK, `{"data":[]}`)

	// A span whose default step is 15s; the configured 30s minimum raises it.
	start := time.Unix(1_700_000_000, 0)
	res, err := New().Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalMetrics,
		Query:  "up",
		Range:  connector.TimeRange{Start: start, End: start.Add(5000 * time.Second)},
		Config: stepConfig(t, server.URL, "30s"),
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.Equal(t, "30", capture.query.Get("step"))
}

func TestQueryRangeStepOverrideNotSentOnInstantQuery(t *testing.T) {
	t.Parallel()
	server, capture := newTestServer(t, http.StatusOK, `{"data":[]}`)

	end := time.Unix(1_700_000_000, 0)
	_, err := New().Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalMetrics,
		Query:  "up",
		Range:  connector.TimeRange{End: end},
		Config: stepConfig(t, server.URL, "30s"),
	})
	require.NoError(t, err)
	require.Equal(t, "/api/v1/query", capture.path)
	require.Empty(t, capture.query.Get("step"))
}

// TestRequestedStepIsRaisedToTheConfiguredMinimum pins the configured step as
// a floor: a request finer than it is raised to it, a coarser request is kept,
// and a request without a step gets the policy's step with the floor applied.
func TestRequestedStepIsRaisedToTheConfiguredMinimum(t *testing.T) {
	t.Parallel()

	start := time.Unix(1_700_000_000, 0)
	tests := []struct {
		name    string
		config  string
		span    time.Duration
		request time.Duration
		want    string
	}{
		{name: "finer request raised to the minimum", config: "30s", span: 5000 * time.Second, request: 3 * time.Second, want: "30"},
		{name: "coarser request kept", config: "30s", span: 5000 * time.Second, request: 120 * time.Second, want: "120"},
		{name: "no request uses the policy with the minimum as floor", config: "30s", span: time.Hour, want: "30"},
		{name: "fractional minimum honoured exactly", config: "15.5s", span: 3875 * time.Second, want: "15.5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server, capture := newTestServer(t, http.StatusOK, `{"data":[]}`)
			_, err := New().Query(context.Background(), connector.QueryRequest{
				Signal: connector.SignalMetrics,
				Query:  "up",
				Range:  connector.TimeRange{Start: start, End: start.Add(tt.span)},
				Step:   tt.request,
				Config: stepConfig(t, server.URL, tt.config),
			})
			require.NoError(t, err)
			require.Equal(t, tt.want, capture.query.Get("step"))
		})
	}
}

// TestRequestedStepIsNotClampedWithoutAMinimum keeps a request finer than the
// gateway's default floor as asked when the configuration declares no minimum.
func TestRequestedStepIsNotClampedWithoutAMinimum(t *testing.T) {
	t.Parallel()
	server, capture := newTestServer(t, http.StatusOK, `{"data":[]}`)
	start := time.Unix(1_700_000_000, 0)
	_, err := New().Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalMetrics,
		Query:  "up",
		Range:  connector.TimeRange{Start: start, End: start.Add(time.Hour)},
		Step:   3 * time.Second,
		Config: endpointConfig(t, server.URL),
	})
	require.NoError(t, err)
	require.Equal(t, "3", capture.query.Get("step"))
}

func TestMinStepReportsOnlyADeclaredMinimum(t *testing.T) {
	t.Parallel()
	stepper, ok := New().(connector.MinStepper)
	require.True(t, ok)

	step, ok := stepper.MinStep(json.RawMessage(`{"endpoint":"https://prom.example.com","step":"30s"}`))
	require.True(t, ok)
	require.Equal(t, 30*time.Second, step)

	_, ok = stepper.MinStep(json.RawMessage(`{"endpoint":"https://prom.example.com"}`))
	require.False(t, ok)

	_, ok = stepper.MinStep(json.RawMessage(`{"endpoint":"https://prom.example.com","step":"soon"}`))
	require.False(t, ok)

	_, ok = stepper.MinStep(nil)
	require.False(t, ok)
}

func stepConfig(t *testing.T, endpoint, step string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"endpoint": endpoint, "step": step})
	require.NoError(t, err)
	return raw
}

func TestStepValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		step    string
		wantErr string
	}{
		{name: "zero", step: `"0s"`, wantErr: `key "step" must be a Go duration greater than 0 and at most 1h`},
		{name: "negative", step: `"-5s"`, wantErr: `key "step" must be a Go duration greater than 0 and at most 1h`},
		{name: "over an hour", step: `"1h1s"`, wantErr: `key "step" must be a Go duration greater than 0 and at most 1h`},
		{name: "not a duration", step: `"soon"`, wantErr: `key "step" must be a Go duration greater than 0 and at most 1h`},
		{name: "not a string", step: `15`, wantErr: `key "step" must be a string`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := New().ValidateConfig(json.RawMessage(`{"endpoint":"https://prom.example.com","step":` + tt.step + `}`))
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestValidateConfig(t *testing.T) {
	t.Parallel()

	require.NoError(t, New().ValidateConfig(json.RawMessage(`{"endpoint":"https://prom.example.com"}`)))
	require.NoError(t, New().ValidateConfig(json.RawMessage(`{"endpoint":"https://prom.example.com","step":"15s"}`)))
	require.NoError(t, New().ValidateConfig(json.RawMessage(`{"endpoint":"https://prom.example.com","headers":{"X-Scope-OrgID":"tenant-a"},"insecureSkipTLS":false}`)))

	err := New().ValidateConfig(json.RawMessage(`{}`))
	require.ErrorIs(t, err, connector.ErrNotConfigured)

	err = New().ValidateConfig(json.RawMessage(`{"endpont":"https://prom.example.com"}`))
	require.ErrorContains(t, err, `unknown key "endpont"`)
}

func TestQueryForwardsBackendTimeoutFromContextDeadline(t *testing.T) {
	t.Parallel()
	server, capture := newTestServer(t, http.StatusOK, `{"data":[]}`)
	ctx, cancel := context.WithTimeout(context.Background(), 17500*time.Millisecond)
	t.Cleanup(cancel)

	_, err := New().Query(ctx, connector.QueryRequest{Signal: connector.SignalMetrics, Query: "up", Config: endpointConfig(t, server.URL)})
	require.NoError(t, err)
	require.Equal(t, "19s", capture.query.Get("timeout"), "the backend outlasts the 17.5s deadline by one second")
}

func TestQueryWithoutDeadlineSendsNoBackendTimeout(t *testing.T) {
	t.Parallel()
	server, capture := newTestServer(t, http.StatusOK, `{"data":[]}`)
	_, err := New().Query(context.Background(), connector.QueryRequest{Signal: connector.SignalMetrics, Query: "up", Config: endpointConfig(t, server.URL)})
	require.NoError(t, err)
	require.Empty(t, capture.query["timeout"])
}

func TestBackendTimeoutOutlastsTheCallerDeadlineByOneSecond(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		remaining time.Duration
		want      string
	}{
		{name: "whole seconds gain the margin", remaining: 17 * time.Second, want: "18s"},
		{name: "fractions round up before the margin", remaining: 17100 * time.Millisecond, want: "19s"},
		{name: "sub second is one plus the margin", remaining: 300 * time.Millisecond, want: "2s"},
		{name: "expired floors to one", remaining: -2 * time.Second, want: "1s"},
		{name: "caps at thirty", remaining: 45 * time.Second, want: "30s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, backendTimeout(tt.remaining))
		})
	}
}

// The caller's deadline must end a slow query, not a backend timeout. The fake
// backend answers 503 errorType "timeout" once its own timeout parameter has
// elapsed; the query must still return only after the caller's context expired.
func TestSlowQueryEndsAtTheCallerDeadlineNotTheBackendTimeout(t *testing.T) {
	t.Parallel()
	var timeoutParam atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		param := r.URL.Query().Get("timeout")
		timeoutParam.Store(param)
		seconds, err := strconv.Atoi(strings.TrimSuffix(param, "s"))
		if err != nil {
			seconds = 1
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Duration(seconds) * time.Second):
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"status":"error","errorType":"timeout","error":"query timed out"}`)
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	t.Cleanup(cancel)
	res, err := New().Query(ctx, connector.QueryRequest{Signal: connector.SignalMetrics, Query: "up", Config: endpointConfig(t, server.URL)})
	require.NoError(t, err)
	require.Equal(t, connector.StateError, res.State)
	require.Equal(t, "3s", timeoutParam.Load(), "backend timeout is ceil(1.5s) plus the margin")
	require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded, "the caller's deadline fired before the backend answered")
}

func TestQueryRetryFollowsErrorType(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		errorType string
		calls     int32
	}{
		// A backend's own query timeout would recur on every retry.
		{name: "backend timeout is not retried", errorType: "timeout", calls: 1},
		{name: "other unavailability is retried", errorType: "unavailable", calls: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusServiceUnavailable)
				fmt.Fprintf(w, `{"status":"error","errorType":%q,"error":"detail never surfaces"}`, tt.errorType)
			}))
			t.Cleanup(server.Close)

			res, err := New().Query(context.Background(), connector.QueryRequest{Signal: connector.SignalMetrics, Query: "up", Config: endpointConfig(t, server.URL)})
			require.NoError(t, err)
			require.Equal(t, connector.StateError, res.State)
			require.Equal(t, tt.calls, calls.Load())
		})
	}
}

func TestQueryRetriesWithoutLimitOnBadRequest(t *testing.T) {
	t.Parallel()

	t.Run("range query falls back without limit", func(t *testing.T) {
		t.Parallel()
		var seenLimits []bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seenLimits = append(seenLimits, r.URL.Query().Has("limit"))
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Has("limit") {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"status":"error","errorType":"bad_data","error":"Unknown name \"limit\""}`)
				return
			}
			fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
		}))
		t.Cleanup(server.Close)

		start := time.Unix(1_700_000_000, 0)
		res, err := New().Query(context.Background(), connector.QueryRequest{
			Signal: connector.SignalMetrics,
			Query:  "up",
			Range:  connector.TimeRange{Start: start, End: start.Add(time.Hour)},
			Config: endpointConfig(t, server.URL),
		})
		require.NoError(t, err)
		require.Equal(t, connector.StateOK, res.State)
		require.Equal(t, []bool{true, false}, seenLimits)
	})

	t.Run("instant query falls back without limit", func(t *testing.T) {
		t.Parallel()
		var seenLimits []bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seenLimits = append(seenLimits, r.URL.Query().Has("limit"))
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Has("limit") {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"status":"error","errorType":"bad_data","error":"Unknown name \"limit\""}`)
				return
			}
			fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
		}))
		t.Cleanup(server.Close)

		res, err := New().Query(context.Background(), connector.QueryRequest{
			Signal: connector.SignalMetrics,
			Query:  "up",
			Config: endpointConfig(t, server.URL),
		})
		require.NoError(t, err)
		require.Equal(t, connector.StateOK, res.State)
		require.Equal(t, []bool{true, false}, seenLimits)
	})

	t.Run("persistent bad request still fails after single retry", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"status":"error","errorType":"bad_data","error":"parse error"}`)
		}))
		t.Cleanup(server.Close)

		res, err := New().Query(context.Background(), connector.QueryRequest{
			Signal: connector.SignalMetrics,
			Query:  "up(",
			Config: endpointConfig(t, server.URL),
		})
		require.NoError(t, err)
		require.Equal(t, connector.StateError, res.State)
		require.Equal(t, int32(2), calls.Load())
	})
}

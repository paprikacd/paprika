package pyroscope

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/dataframe"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func f07FlamebearerPayload(appName, buildID string, parse, decode, serialize, other int64) []byte {
	total := parse + decode + serialize + other
	decodeIncl := decode + other
	payload := map[string]any{
		"version": 1,
		"flamebearer": map[string]any{
			"names":    []string{"total", "Request", "Parse", "Decode", "Serialize", "Other"},
			"numTicks": total,
			"levels": [][]int64{
				{0, total, 0, 0},
				{0, total, 0, 1},
				{0, parse, parse, 2, 0, decodeIncl, decode, 3, 0, serialize, serialize, 4},
				{parse, other, other, 5},
			},
		},
		"metadata": map[string]any{
			"format":     "single",
			"appName":    appName,
			"spyName":    "gospy",
			"units":      "samples",
			"sampleRate": 100,
			"buildId":    buildID,
		},
	}
	raw, _ := json.Marshal(payload)
	return raw
}

func TestPyroscopeQuery_AuthorizedAndF07Reconciliation(t *testing.T) {
	t.Parallel()

	var capturedAuth string
	var capturedMaxNodes string
	conn := Pyroscope{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			capturedAuth = r.Header.Get("Authorization")
			capturedMaxNodes = r.URL.Query().Get("max-nodes")
			body := f07FlamebearerPayload("checkout-api", "v2.8.1", 180, 240, 120, 60)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(body)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	start := time.Date(2026, 11, 11, 9, 41, 0, 0, time.UTC)
	res, err := conn.Query(context.Background(), connector.QueryRequest{
		Signal:      connector.SignalRecords,
		Config:      json.RawMessage(`{"endpoint":"https://pyroscope.internal.test"}`),
		Credentials: []byte("secret-token-123"),
		Query:       `process_cpu:cpu:nanoseconds:cpu:nanoseconds{service_name="checkout-api",version="v2.8.1"}`,
		Range:       connector.TimeRange{Start: start, End: start.Add(60 * time.Second)},
		Limit:       99999, // clamped to maxAllowedNodes
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.Equal(t, "Bearer secret-token-123", capturedAuth)
	require.Equal(t, "4096", capturedMaxNodes)

	frame, err := dataframe.Decode(res.Data)
	require.NoError(t, err)
	require.Len(t, frame.Rows, 4)

	var totalSamples float64
	for _, row := range frame.Rows {
		num, ok := row[3].(json.Number)
		require.True(t, ok)
		n, convErr := num.Float64()
		require.NoError(t, convErr)
		totalSamples += n
	}
	require.Equal(t, 600.0, totalSamples)
	require.Equal(t, "v2.8.1", frame.Rows[0][7])
	durNum, ok := frame.Rows[0][10].(json.Number)
	require.True(t, ok)
	dur, convErr := durNum.Float64()
	require.NoError(t, convErr)
	require.Equal(t, 60.0, dur)

	// Health probe with zero Range defaults cleanly to bounded 5m window.
	probeRes, err := conn.Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalRecords,
		Config: json.RawMessage(`{"endpoint":"https://pyroscope.internal.test"}`),
		Query:  `process_cpu:cpu:nanoseconds:cpu:nanoseconds{}`,
		Limit:  1,
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, probeRes.State)
	probeFrame, err := dataframe.Decode(probeRes.Data)
	require.NoError(t, err)
	require.Len(t, probeFrame.Rows, 1)
	require.True(t, probeFrame.Truncated)
}

func TestPyroscopeQuery_AuthLimitsTimeoutAndAbsentProfile(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 11, 11, 9, 41, 0, 0, time.UTC)
	baseReq := connector.QueryRequest{
		Signal: connector.SignalRecords,
		Config: json.RawMessage(`{"endpoint":"https://pyroscope.internal.test"}`),
		Query:  `process_cpu{service_name="checkout-api"}`,
		Range:  connector.TimeRange{Start: start, End: start.Add(time.Minute)},
	}

	// 403 forbidden -> StateForbidden without leaking credentials
	forbiddenConn := Pyroscope{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(bytes.NewReader(nil))}, nil
		}),
	}
	res, err := forbiddenConn.Query(context.Background(), baseReq)
	require.NoError(t, err)
	require.Equal(t, connector.StateForbidden, res.State)

	// 404 absent profile -> StateNotAvailable
	absentConn := Pyroscope{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewReader(nil))}, nil
		}),
	}
	res, err = absentConn.Query(context.Background(), baseReq)
	require.NoError(t, err)
	require.Equal(t, connector.StateNotAvailable, res.State)

	// Timeout -> StateError with sanitized timeout reason
	timeoutConn := Pyroscope{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, context.DeadlineExceeded
		}),
	}
	res, err = timeoutConn.Query(context.Background(), baseReq)
	require.NoError(t, err)
	require.Equal(t, connector.StateError, res.State)
	require.Contains(t, res.Reason, "timed out")

	// Window exceeding 24h bound -> ErrUnsupported
	tooWide := baseReq
	tooWide.Range.End = start.Add(25 * time.Hour)
	res, err = forbiddenConn.Query(context.Background(), tooWide)
	require.ErrorIs(t, err, connector.ErrUnsupported)
	require.Equal(t, connector.StateNotAvailable, res.State)
}

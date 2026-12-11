package insights

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector/pyroscope"
)

type profileRoundTripFunc func(*http.Request) (*http.Response, error)

func (f profileRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func makePyroscopeJSON(appName, buildID, units string, parse, decode, serialize, other int64) []byte {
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
			"units":      units,
			"sampleRate": 100,
			"buildId":    buildID,
		},
	}
	raw, _ := json.Marshal(payload)
	return raw
}

func TestFetchAuthorizedProfile_ReproducesF07CanonicalAccounting(t *testing.T) {
	t.Parallel()

	conn := pyroscope.Pyroscope{
		Transport: profileRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			q := r.URL.Query().Get("query")
			var body []byte
			if q == "control-query" {
				body = makePyroscopeJSON("checkout-api", "v2.8.0", "samples", 200, 100, 150, 50)
			} else {
				body = makePyroscopeJSON("checkout-api", "v2.8.1", "samples", 180, 240, 120, 60)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(body)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	start := time.Date(2026, 11, 11, 9, 41, 0, 0, time.UTC)
	end := start.Add(60 * time.Second)
	reqs := int64(1000)

	control, state, err := FetchAuthorizedProfile(context.Background(), conn, &LiveProfileQueryRequest{
		ID:          "live-control",
		Role:        "control",
		Label:       "Control (v2.8.0)",
		ProviderID:  "pyroscope-prod",
		Config:      json.RawMessage(`{"endpoint":"https://pyroscope.internal.test"}`),
		Credentials: []byte("auth-tok"),
		Query:       "control-query",
		Start:       start,
		End:         end,
		Requests:    &reqs,
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, state)
	require.Equal(t, "live", control.SourceKind)
	require.Equal(t, "cpu", control.ProfileType)
	require.Equal(t, "samples", control.Unit)
	require.Equal(t, float64(10), control.SampleWeightMs)
	require.Equal(t, 60, control.CaptureDurationSeconds)
	require.Equal(t, "v2.8.0", control.BuildID)

	canary, state, err := FetchAuthorizedProfile(context.Background(), conn, &LiveProfileQueryRequest{
		ID:          "live-canary",
		Role:        "canary",
		Label:       "Canary (v2.8.1)",
		ProviderID:  "pyroscope-prod",
		Config:      json.RawMessage(`{"endpoint":"https://pyroscope.internal.test"}`),
		Credentials: []byte("auth-tok"),
		Query:       "canary-query",
		Start:       start,
		End:         end,
		Requests:    &reqs,
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, state)

	var ctrlSum, canSum int64
	for _, s := range control.Stacks {
		ctrlSum += s.ExclusiveSamples
	}
	for _, s := range canary.Stacks {
		canSum += s.ExclusiveSamples
	}
	// Exact F07 accounting: 500 -> 600 samples = 5.0 -> 6.0 s CPU = 5.0 -> 6.0 ms/request
	require.Equal(t, int64(500), ctrlSum)
	require.Equal(t, int64(600), canSum)
}

package opencost

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/dataframe"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
)

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOpenCostQuery_F08ReconciledFrameAndAuth(t *testing.T) {
	t.Parallel()

	payload, _ := json.Marshal(map[string]any{
		"code": 200,
		"data": []map[string]any{
			{
				"v2.8.0": map[string]float64{
					"cpuCost": 50, "ramCost": 26,
					"pvCost": 26, "networkCost": 12, "sharedCost": 6,
				},
				"v2.8.1": map[string]float64{
					"cpuCost": 54, "ramCost": 30,
					"pvCost": 30, "networkCost": 12, "sharedCost": 6,
				},
				"__idle__": map[string]float64{
					"cpuCost": 20, "pvCost": 16, "networkCost": 6, "sharedCost": 6,
				},
			},
		},
	})

	var capturedAuth, capturedWindow string
	conn := OpenCost{
		Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
			capturedAuth = r.Header.Get("Authorization")
			capturedWindow = r.URL.Query().Get("window")
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(payload)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	res, err := conn.Query(context.Background(), connector.QueryRequest{
		Signal:      connector.SignalRecords,
		Config:      json.RawMessage(`{"endpoint":"https://opencost.internal.test"}`),
		Credentials: []byte("oc-token"),
		Query:       `{"window":"24h","aggregate":"label:version","currency":"AUD","controlKey":"v2.8.0","canaryKey":"v2.8.1"}`,
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateOK, res.State)
	require.Equal(t, "Bearer oc-token", capturedAuth)
	require.Equal(t, "24h", capturedWindow)

	frame, err := dataframe.Decode(res.Data)
	require.NoError(t, err)
	require.Len(t, frame.Rows, 12) // 3 cohorts × 4 categories

	totals := map[string]float64{}
	for _, row := range frame.Rows {
		cohort, ok := row[0].(string)
		require.True(t, ok)
		amtNum, ok := row[2].(json.Number)
		require.True(t, ok)
		amount, convErr := amtNum.Float64()
		require.NoError(t, convErr)
		require.Equal(t, "AUD", row[3])
		hoursNum, ok := row[4].(json.Number)
		require.True(t, ok)
		hours, convErr := hoursNum.Float64()
		require.NoError(t, convErr)
		require.Equal(t, 24.0, hours)
		require.Equal(t, "list_price_allocation", row[5])
		totals[cohort] += amount
	}
	require.Equal(t, 120.0, totals["control"])
	require.Equal(t, 132.0, totals["canary"])
	require.Equal(t, 48.0, totals["unallocated"])

	// Window > 7 days rejected cleanly
	badRes, err := conn.Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalRecords,
		Config: json.RawMessage(`{"endpoint":"https://opencost.internal.test"}`),
		Query:  `{"window":"720h"}`,
	})
	require.ErrorIs(t, err, connector.ErrUnsupported)
	require.Equal(t, connector.StateNotAvailable, badRes.State)

	// 403 maps cleanly to StateForbidden
	deniedConn := OpenCost{
		Transport: rtFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(bytes.NewReader(nil))}, nil
		}),
	}
	deniedRes, err := deniedConn.Query(context.Background(), connector.QueryRequest{
		Signal: connector.SignalRecords,
		Config: json.RawMessage(`{"endpoint":"https://opencost.internal.test"}`),
		Query:  "24h",
	})
	require.NoError(t, err)
	require.Equal(t, connector.StateForbidden, deniedRes.State)
}

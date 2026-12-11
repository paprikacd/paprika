package insights

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

type costRoundTripFunc func(*http.Request) (*http.Response, error)

func (f costRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBuildAndFetchCostAllocationLedger_F08Fixture(t *testing.T) {
	t.Parallel()

	// Verify exact F08 24-hour AUD fixture via authorized OpenCost adapter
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

	var capturedAuth string
	var capturedWindow string
	ledger, err := FetchOpenCostAllocation(context.Background(), &OpenCostAllocationRequest{
		Endpoint:      "https://opencost.internal.test",
		Credentials:   "oc-secret-tok",
		Currency:      "AUD",
		IntervalHours: 24,
		ControlKey:    "v2.8.0",
		CanaryKey:     "v2.8.1",
		Outcomes: CostOutcomePopulations{
			ControlAttempts:    i64(100000),
			CanaryAttempts:     i64(100000),
			ControlCompletions: i64(99600),
			CanaryCompletions:  i64(93800),
			Retries:            0,
			WindowCompatible:   true,
		},
		Transport: costRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			capturedAuth = r.Header.Get("Authorization")
			capturedWindow = r.URL.Query().Get("window")
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(payload)),
				Header:     make(http.Header),
			}, nil
		}),
	})
	require.NoError(t, err)
	require.Equal(t, "Bearer oc-secret-tok", capturedAuth)
	require.Equal(t, "24h", capturedWindow)
	require.Equal(t, "AUD", ledger.Currency)
	require.Equal(t, 24, ledger.IntervalHours)
	require.True(t, ledger.Reconciles)
	require.False(t, ledger.UnallocatedIncludedInCohortRatios)

	require.Equal(t, 120.0, ledger.ControlTotal)
	require.Equal(t, 132.0, ledger.CanaryTotal)
	require.Equal(t, 48.0, ledger.UnallocatedTotal)
	require.Equal(t, 300.0, ledger.GrandTotal)

	require.Equal(t, 180.0, ledger.Rows[0].Total) // Compute
	require.Equal(t, 72.0, ledger.Rows[1].Total)  // Database
	require.Equal(t, 30.0, ledger.Rows[2].Total)  // Network
	require.Equal(t, 18.0, ledger.Rows[3].Total)  // Observability

	require.True(t, ledger.Per1000Attempts.Available)
	require.InDelta(t, 1.2, *ledger.Per1000Attempts.ControlPer1000, 1e-6)
	require.InDelta(t, 1.32, *ledger.Per1000Attempts.CanaryPer1000, 1e-6)
	require.InDelta(t, 10.0, *ledger.Per1000Attempts.IncreasePercent, 1e-4)

	require.True(t, ledger.Per1000Completions.Available)
	require.InDelta(t, 1.204819, *ledger.Per1000Completions.ControlPer1000, 1e-6)
	require.InDelta(t, 1.407249, *ledger.Per1000Completions.CanaryPer1000, 1e-6)
	require.InDelta(t, 16.8017, *ledger.Per1000Completions.IncreasePercent, 1e-4)

	// Zero or missing denominator -> unavailable (never 0 or Infinity)
	zeroDenom, err := BuildIntervalCostAllocationLedger(
		"AUD",
		24,
		CostBasisSyntheticAllocation,
		"24h",
		ledger.Rows,
		CostOutcomePopulations{
			ControlAttempts:  i64(0),
			CanaryAttempts:   i64(100000),
			WindowCompatible: true,
		},
	)
	require.NoError(t, err)
	require.False(t, zeroDenom.Per1000Attempts.Available)
	require.Nil(t, zeroDenom.Per1000Attempts.ControlPer1000)
	require.False(t, zeroDenom.Per1000Completions.Available)
}

package insights

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResultKeyNonFiniteAndNegativeZero(t *testing.T) {
	t.Parallel()
	base := &Query{
		ProviderID: "prometheus",
		Kind:       "metrics",
		Query:      `sum(rate(http_requests_total[5m]))`,
		Start:      0,
		End:        3600,
		Step:       15,
	}
	negZero := *base
	negZero.Start = math.Copysign(0, -1)
	require.Equal(t, resultKey("local", base), resultKey("local", &negZero), "-0.0 and +0.0 must share the same cache key")

	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		qStart := *base
		qStart.Start = bad
		require.Empty(t, resultKey("local", &qStart))

		qEnd := *base
		qEnd.End = bad
		require.Empty(t, resultKey("local", &qEnd))

		qStep := *base
		qStep.Step = bad
		require.Empty(t, resultKey("local", &qStep))
	}
}

func BenchmarkResultKey(b *testing.B) {
	q := &Query{
		ProviderID: "observe-prometheus",
		Kind:       "metrics",
		Query:      `sum by (service) (rate(http_requests_total{namespace="prod"}[5m]))`,
		Start:      1700000000,
		End:        1700003600,
		Step:       15,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if k := resultKey("scope-digest-abcdef0123456789", q); len(k) != 64 {
			b.Fatalf("unexpected key len %d", len(k))
		}
	}
}

package insights

import (
	"testing"
	"time"
)

func TestEvidenceCoverageF03Contract(t *testing.T) {
	start := time.Date(2026, 11, 11, 9, 41, 0, 0, time.UTC).UnixMilli()
	end := time.Date(2026, 11, 11, 9, 53, 0, 0, time.UTC).UnixMilli()
	const oneMinMs = int64(time.Minute / time.Millisecond)

	if got := ExpectedBinCount(start, end, oneMinMs); got != 12 {
		t.Fatalf("ExpectedBinCount([09:41, 09:53), 1m) = %d, want 12", got)
	}

	// Ordinary event-driven log silence is no_data, never missing_expected.
	if got := ClassifyIntervalCoverage("instrumented", ExpectationEventDriven, nil, false, false, false, 0, false); got != CoverageNoData {
		t.Fatalf("quiet event-driven log = %q, want %q", got, CoverageNoData)
	}

	// Heartbeat log silence IS missing_expected.
	if got := ClassifyIntervalCoverage("instrumented", ExpectationHeartbeat, nil, false, false, false, 0, false); got != CoverageMissingExpected {
		t.Fatalf("absent heartbeat log = %q, want %q", got, CoverageMissingExpected)
	}

	// Configured 10% trace sampling stays CoverageSampled with CollectionCoverage="unknown".
	policy := NormalizedSamplingPolicy(10, "configured")
	if policy.CollectionCoverage != "unknown" {
		t.Fatalf("CollectionCoverage = %q, want unknown", policy.CollectionCoverage)
	}
	if got := ClassifyIntervalCoverage("instrumented", ExpectationNone, &policy, false, false, false, 3, false); got != CoverageSampled {
		t.Fatalf("sampled traces = %q, want %q", got, CoverageSampled)
	}

	// Uninstrumented external source stays CoverageUninstrumented.
	if got := ClassifyIntervalCoverage("uninstrumented", ExpectationNone, nil, false, false, false, 0, false); got != CoverageUninstrumented {
		t.Fatalf("uninstrumented source = %q, want %q", got, CoverageUninstrumented)
	}

	// Zero-valued observation, no-data, missing-expected, and failed-query remain distinct.
	if got := ClassifyIntervalCoverage("instrumented", ExpectationPeriodicBins, nil, false, false, false, 1, true); got != CoverageZeroValued {
		t.Fatalf("observed zero = %q, want %q", got, CoverageZeroValued)
	}
	if got := ClassifyIntervalCoverage("instrumented", ExpectationPeriodicBins, nil, true, false, false, 0, false); got != CoverageFailed {
		t.Fatalf("failed query = %q, want %q", got, CoverageFailed)
	}
}

package insights

import "math"

// EvidenceCoverageState is the closed vocabulary for signal evidence availability
// shared across coverage matrices, release comparison, trace/log correlation, and captures.
type EvidenceCoverageState string

const (
	CoverageReceived        EvidenceCoverageState = "received"
	CoverageZeroValued      EvidenceCoverageState = "zero_valued"
	CoverageNoData          EvidenceCoverageState = "no_data"
	CoverageMissingExpected EvidenceCoverageState = "missing_expected"
	CoverageSampled         EvidenceCoverageState = "sampled"
	CoverageStale           EvidenceCoverageState = "stale"
	CoverageFailed          EvidenceCoverageState = "failed"
	CoveragePartial         EvidenceCoverageState = "partial"
	CoverageUninstrumented  EvidenceCoverageState = "uninstrumented"
)

// ExpectedObservationKind distinguishes signals with periodic expectations from quiet event streams.
// Ordinary event-driven log silence never establishes a missing_expected collection outage.
type ExpectedObservationKind string

const (
	ExpectationNone         ExpectedObservationKind = "none"
	ExpectationPeriodicBins ExpectedObservationKind = "expected_bins"
	ExpectationHeartbeat    ExpectedObservationKind = "expected_heartbeat"
	ExpectationEventDriven  ExpectedObservationKind = "event_driven"
)

// ExpectedObservationPolicy defines when an absent observation constitutes a real gap.
type ExpectedObservationPolicy struct {
	Kind         ExpectedObservationKind `json:"kind"`
	BinSeconds   int                     `json:"binSeconds,omitempty"`
	ExpectedBins int                     `json:"expectedBins,omitempty"`
	ReceivedBins int                     `json:"receivedBins,omitempty"`
}

// SamplingPolicy describes configured sampling independently from measured collection coverage.
// A configured sampling percentage (for example 10%) is never equivalent to measured 10% coverage.
type SamplingPolicy struct {
	ConfiguredPercent  *float64 `json:"configuredPercent,omitempty"`
	Basis              string   `json:"basis,omitempty"`
	CollectionCoverage string   `json:"collectionCoverage"` // "unknown" or "measured"
}

// EvidenceProvenance identifies the source, query, scope and bounds that produced an evidence slice.
type EvidenceProvenance struct {
	ProviderID      string `json:"providerId,omitempty"`
	SourceName      string `json:"sourceName,omitempty"`
	Query           string `json:"query,omitempty"`
	Service         string `json:"service,omitempty"`
	Environment     string `json:"environment,omitempty"`
	Region          string `json:"region,omitempty"`
	Route           string `json:"route,omitempty"`
	WindowStartMs   int64  `json:"windowStartMs,omitempty"`
	WindowEndMs     int64  `json:"windowEndMs,omitempty"`
	Instrumentation string `json:"instrumentation,omitempty"` // "instrumented", "uninstrumented", "unknown"
}

// EvidenceCoverageInterval records the coverage state for one half-open [StartMs, EndMs) interval.
type EvidenceCoverageInterval struct {
	StartMs int64                 `json:"startMs"`
	EndMs   int64                 `json:"endMs"`
	State   EvidenceCoverageState `json:"state"`
	Detail  string                `json:"detail,omitempty"`
}

// EvidenceCoverage attaches typed coverage and provenance semantics to a normalized QueryResult.
type EvidenceCoverage struct {
	State       EvidenceCoverageState      `json:"state"`
	Expectation *ExpectedObservationPolicy `json:"expectation,omitempty"`
	Sampling    *SamplingPolicy            `json:"sampling,omitempty"`
	Provenance  *EvidenceProvenance        `json:"provenance,omitempty"`
	Gaps        []EvidenceCoverageInterval `json:"gaps,omitempty"`
	FailureCode string                     `json:"failureCode,omitempty"`
}

// ClassifyIntervalCoverage evaluates one half-open bin under separate expectation, sampling,
// instrumentation and execution rules:
//   - Failed queries stay CoverageFailed.
//   - Uninstrumented sources stay CoverageUninstrumented.
//   - Configured sampling stays CoverageSampled (never claims measured coverage equal to sampling %).
//   - Observed zero values stay CoverageZeroValued (distinct from CoverageNoData and CoverageMissingExpected).
//   - Absence produces CoverageMissingExpected ONLY under periodic/heartbeat expectations; ordinary
//     event-driven silence produces CoverageNoData.
func ClassifyIntervalCoverage(
	instrumentation string,
	expectation ExpectedObservationKind,
	sampling *SamplingPolicy,
	queryFailed bool,
	truncated bool,
	stale bool,
	observedCount int,
	observedZero bool,
) EvidenceCoverageState {
	if queryFailed {
		return CoverageFailed
	}
	if instrumentation == "uninstrumented" {
		return CoverageUninstrumented
	}
	if sampling != nil && sampling.ConfiguredPercent != nil {
		return CoverageSampled
	}
	if observedCount > 0 {
		return classifyObservedBin(truncated, observedZero)
	}
	return classifyEmptyBin(stale, expectation)
}

func classifyObservedBin(truncated, observedZero bool) EvidenceCoverageState {
	if truncated {
		return CoveragePartial
	}
	if observedZero {
		return CoverageZeroValued
	}
	return CoverageReceived
}

func classifyEmptyBin(stale bool, expectation ExpectedObservationKind) EvidenceCoverageState {
	if stale {
		return CoverageStale
	}
	if expectation == ExpectationPeriodicBins || expectation == ExpectationHeartbeat {
		return CoverageMissingExpected
	}
	return CoverageNoData
}

// ExpectedBinCount computes the exact count of half-open bins in [startMs, endMs).
func ExpectedBinCount(startMs, endMs, binMs int64) int {
	if endMs <= startMs || binMs <= 0 {
		return 0
	}
	return int(math.Ceil(float64(endMs-startMs) / float64(binMs)))
}

// NormalizedSamplingPolicy guarantees collectionCoverage defaults to "unknown" rather than
// inferring coverage from a configured sampling percentage.
func NormalizedSamplingPolicy(configuredPercent float64, basis string) SamplingPolicy {
	pct := configuredPercent
	return SamplingPolicy{
		ConfiguredPercent:  &pct,
		Basis:              basis,
		CollectionCoverage: "unknown",
	}
}

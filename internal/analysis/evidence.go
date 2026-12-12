package analysis

import (
	"fmt"
	"math"
	"time"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

// Typed check outcomes align 1:1 with RolloutCheckOutcome.
const (
	OutcomePass         = "Pass"
	OutcomeFail         = "Fail"
	OutcomeMissing      = "Missing"
	OutcomeStale        = "Stale"
	OutcomePartial      = "Partial"
	OutcomeError        = "Error"
	OutcomeInconclusive = "Inconclusive"
)

// TypedEvidence carries structured, non-prose observations for one analysis check.
type TypedEvidence struct {
	Metric              string
	Unit                string
	ThresholdOperator   string
	ThresholdValue      *float64
	ThresholdDisplay    string
	ObservedValue       *float64
	BaselineValue       *float64
	Samples             int64
	Failures            int64
	MinSamples          int64
	CoveragePercent     *float64
	MinCoveragePercent  *float64
	WindowSeconds       int32
	MaxStalenessSeconds int32
	FreshnessSeconds    *int64
	Source              string
	Outcome             string
	DryRun              bool
	Eligible            bool
	IneligibleReason    string
	ObservedAt          time.Time
}

func float64Ptr(v float64) *float64 {
	return &v
}

func int64Ptr(v int64) *int64 {
	return &v
}

func clampInt32(v int) int32 {
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	if v < math.MinInt32 {
		return math.MinInt32
	}
	return int32(v)
}

func (a *CELAnalyzer) now() time.Time {
	if a != nil && a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

// applyEligibilityBounds enforces minimum sample count, minimum coverage,
// freshness/staleness limits, and fail-closed non-pass invariants.
func applyEligibilityBounds(res *Result, check *pipelinesv1alpha1.AnalysisCheck, now time.Time) Result {
	out := *res
	ev := ensureEvidenceMetadata(&out, check, now)
	if isIneligibleOutcome(ev.Outcome) {
		ev.Eligible = false
		out.Passed = false
		return out
	}
	if reason, outcome := checkEligibilityViolation(ev); outcome != "" {
		ev.Outcome = outcome
		ev.Eligible = false
		ev.IneligibleReason = reason
		out.Passed = false
		out.Message = fmt.Sprintf("%s (%s)", out.Message, reason)
		return out
	}
	ev.Eligible = true
	out.Passed = ev.Outcome == OutcomePass
	return out
}

func ensureEvidenceMetadata(res *Result, check *pipelinesv1alpha1.AnalysisCheck, now time.Time) *TypedEvidence {
	if res.Evidence == nil {
		outcome := OutcomeFail
		if res.Passed {
			outcome = OutcomePass
		}
		res.Evidence = &TypedEvidence{
			Outcome:    outcome,
			Eligible:   true,
			ObservedAt: now,
		}
	}
	ev := res.Evidence
	applyEvidenceDefaults(ev, check, now)
	applyEvidenceBoundsConfig(ev, check)
	return ev
}

func applyEvidenceDefaults(ev *TypedEvidence, check *pipelinesv1alpha1.AnalysisCheck, now time.Time) {
	ev.DryRun = check.DryRun
	if check.Unit != "" {
		ev.Unit = check.Unit
	}
	if ev.WindowSeconds == 0 && check.WindowSeconds > 0 {
		ev.WindowSeconds = clampInt32(check.WindowSeconds)
	}
	if ev.ObservedAt.IsZero() {
		ev.ObservedAt = now
	}
	if ev.FreshnessSeconds == nil {
		age := max(int64(now.Sub(ev.ObservedAt).Seconds()), 0)
		ev.FreshnessSeconds = int64Ptr(age)
	}
}

func applyEvidenceBoundsConfig(ev *TypedEvidence, check *pipelinesv1alpha1.AnalysisCheck) {
	if check.MinSamples != nil && *check.MinSamples > 0 {
		ev.MinSamples = int64(*check.MinSamples)
	}
	if check.MinCoveragePercent != nil {
		ev.MinCoveragePercent = float64Ptr(float64(*check.MinCoveragePercent))
	}
	if check.MaxStalenessSeconds != nil && *check.MaxStalenessSeconds > 0 {
		ev.MaxStalenessSeconds = *check.MaxStalenessSeconds
	}
}

func checkEligibilityViolation(ev *TypedEvidence) (reason, outcome string) {
	if ev.MaxStalenessSeconds > 0 && ev.FreshnessSeconds != nil && *ev.FreshnessSeconds > int64(ev.MaxStalenessSeconds) {
		return fmt.Sprintf("observation age %ds exceeds max staleness %ds", *ev.FreshnessSeconds, ev.MaxStalenessSeconds), OutcomeStale
	}
	if ev.MinSamples > 0 && ev.Samples < ev.MinSamples {
		return fmt.Sprintf("observed %d samples, minimum required is %d", ev.Samples, ev.MinSamples), OutcomePartial
	}
	if ev.MinCoveragePercent != nil {
		observedCov := 0.0
		if ev.CoveragePercent != nil {
			observedCov = *ev.CoveragePercent
		}
		if ev.CoveragePercent == nil || observedCov < *ev.MinCoveragePercent {
			return fmt.Sprintf("sample coverage %.1f%% below required %.1f%%", observedCov, *ev.MinCoveragePercent), OutcomePartial
		}
	}
	return "", ""
}

func isIneligibleOutcome(outcome string) bool {
	switch outcome {
	case OutcomeMissing, OutcomeStale, OutcomePartial, OutcomeError, OutcomeInconclusive:
		return true
	default:
		return false
	}
}

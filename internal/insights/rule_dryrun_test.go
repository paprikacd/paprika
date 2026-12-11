package insights

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func floatPtr(v float64) *float64 { return &v }

func f11FixtureObservations() []RuleDryRunObservation {
	base := time.Date(2026, 11, 11, 9, 0, 0, 0, time.UTC)
	vals := []float64{0.5, 1.2, 1.3, 1.4, 0.8, 0.6}
	out := make([]RuleDryRunObservation, 0, len(vals))
	for i, v := range vals {
		out = append(out, RuleDryRunObservation{
			Timestamp: base.Add(time.Duration(i) * time.Minute),
			Value:     floatPtr(v),
			Status:    RuleObsObserved,
		})
	}
	return out
}

func TestEvaluateHistoricalRuleDryRun_F11Fixture(t *testing.T) {
	spec := RuleDryRunSpec{
		RuleRevision:   "rule-rev-1",
		QueryRevision:  "query-rev-1",
		InputIdentity:  "checkout-api:error-ratio:2026-11-11T09:00Z/09:05Z",
		MetricLabel:    "error ratio",
		Unit:           "%",
		Operator:       RuleOpGT,
		Threshold:      1.0,
		CadenceSeconds: 60,
		HoldSeconds:    120,
		InitialState:   RuleStateNormal,
		NoDataPolicy:   RuleNoDataUnspecified,
	}

	receipt, err := EvaluateHistoricalRuleDryRun(&spec, f11FixtureObservations())
	require.NoError(t, err)
	require.Equal(t, RuleDryRunEngineName, receipt.Engine)
	require.Equal(t, RuleDryRunEngineVersion, receipt.EngineVersion)
	require.Equal(t, "simulated", receipt.RunMode)
	require.False(t, receipt.ExternalEngineParityClaim)
	require.Equal(t, 1, receipt.TotalFiringEpisodes)

	states := make([]RuleEvaluationState, len(receipt.Steps))
	for i, s := range receipt.Steps {
		states[i] = s.State
	}
	require.Equal(t, []RuleEvaluationState{
		RuleStateNormal,  // 09:00 (0.5%)
		RuleStatePending, // 09:01 (1.2%, elapsed 0s)
		RuleStatePending, // 09:02 (1.3%, elapsed 60s)
		RuleStateFiring,  // 09:03 (1.4%, elapsed 120s)
		RuleStateNormal,  // 09:04 (0.8%)
		RuleStateNormal,  // 09:05 (0.6%)
	}, states)

	require.Len(t, receipt.PendingEpisodes, 1)
	require.Equal(t, "09:01", receipt.PendingEpisodes[0].Start.Format("15:04"))
	require.Equal(t, "09:03", receipt.PendingEpisodes[0].EndExclusive.Format("15:04"))
	require.Equal(t, 120, receipt.PendingEpisodes[0].DurationSeconds)

	require.Len(t, receipt.FiringEpisodes, 1)
	require.Equal(t, "09:03", receipt.FiringEpisodes[0].Start.Format("15:04"))
	require.Equal(t, "09:04", receipt.FiringEpisodes[0].EndExclusive.Format("15:04"))
	require.Equal(t, 60, receipt.FiringEpisodes[0].DurationSeconds)
}

func TestEvaluateHistoricalRuleDryRun_UnknownGapAndElapsedDuration(t *testing.T) {
	spec := RuleDryRunSpec{
		RuleRevision:   "rule-rev-1",
		QueryRevision:  "query-rev-1",
		InputIdentity:  "checkout-api:gap",
		MetricLabel:    "error ratio",
		Unit:           "%",
		Operator:       RuleOpGT,
		Threshold:      1.0,
		CadenceSeconds: 60,
		HoldSeconds:    120,
		NoDataPolicy:   RuleNoDataUnspecified,
	}

	// Missing 09:02 observation cannot imply firing at 09:03 when no-data policy is unspecified.
	obs := f11FixtureObservations()
	obs[2] = RuleDryRunObservation{
		Timestamp: obs[2].Timestamp,
		Value:     nil,
		Status:    RuleObsMissing,
	}
	receipt, err := EvaluateHistoricalRuleDryRun(&spec, obs)
	require.NoError(t, err)
	require.Equal(t, RuleStateUnknown, receipt.Steps[2].State)
	require.Equal(t, RuleStatePending, receipt.Steps[3].State)
	require.Equal(t, 0, receipt.TotalFiringEpisodes)

	// Two positive observations only 60s apart do not prove 120s elapsed hold.
	twoPositive := obs[:3]
	twoPositive[2] = RuleDryRunObservation{
		Timestamp: obs[1].Timestamp.Add(60 * time.Second),
		Value:     floatPtr(1.5),
		Status:    RuleObsObserved,
	}
	twoReceipt, err := EvaluateHistoricalRuleDryRun(&spec, twoPositive)
	require.NoError(t, err)
	require.Equal(t, 0, twoReceipt.TotalFiringEpisodes)
	require.Equal(t, RuleStatePending, twoReceipt.Steps[2].State)

	// Counter-reset / stale / invalid samples remain explicit and never silently evaluate true.
	base := time.Date(2026, 11, 11, 9, 0, 0, 0, time.UTC)
	specialObs := []RuleDryRunObservation{
		{Timestamp: base, Value: floatPtr(1.5), Status: RuleObsObserved},
		{Timestamp: base.Add(time.Minute), Value: floatPtr(1.5), Status: RuleObsStale},
		{Timestamp: base.Add(2 * time.Minute), Value: floatPtr(1.5), Status: RuleObsCounterReset},
		{Timestamp: base.Add(3 * time.Minute), Value: nil, Status: RuleObsInvalid},
	}
	specialReceipt, err := EvaluateHistoricalRuleDryRun(&spec, specialObs)
	require.NoError(t, err)
	require.Equal(t, RuleStatePending, specialReceipt.Steps[0].State)
	require.Equal(t, RuleStateUnknown, specialReceipt.Steps[1].State)
	require.Equal(t, RuleStateUnknown, specialReceipt.Steps[2].State)
	require.Equal(t, RuleStateUnknown, specialReceipt.Steps[3].State)
	require.Equal(t, 0, specialReceipt.TotalFiringEpisodes)
}

func TestCompareRuleDryRunRevisions(t *testing.T) {
	obs := f11FixtureObservations()
	baseSpec := RuleDryRunSpec{
		RuleRevision:   "rev-1",
		QueryRevision:  "q-1",
		InputIdentity:  "input-1",
		MetricLabel:    "error ratio",
		Unit:           "%",
		Operator:       RuleOpGT,
		Threshold:      1.0,
		CadenceSeconds: 60,
		HoldSeconds:    120,
	}
	candSpec := baseSpec
	candSpec.RuleRevision = "rev-2"
	candSpec.HoldSeconds = 60

	r1, err := EvaluateHistoricalRuleDryRun(&baseSpec, obs)
	require.NoError(t, err)
	r2, err := EvaluateHistoricalRuleDryRun(&candSpec, obs)
	require.NoError(t, err)

	diff, err := CompareRuleDryRunRevisions(r1, r2)
	require.NoError(t, err)
	require.Len(t, diff.ChangedSteps, 1)
	require.Equal(t, "09:02", diff.ChangedSteps[0].Timestamp.Format("15:04"))
	require.Equal(t, RuleStatePending, diff.ChangedSteps[0].BaselineState)
	require.Equal(t, RuleStateFiring, diff.ChangedSteps[0].CandidateState)
	require.Equal(t, 0, diff.FiringEpisodeDelta)
}

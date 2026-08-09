package vkeprofile

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const sizingMiB int64 = 1024 * 1024

func TestSizingVocabularyIsStable(t *testing.T) {
	t.Parallel()
	require.Equal(t, RecommendationAction("blocked"), ActionBlocked)
	require.Equal(t, RecommendationAction("unchanged"), ActionUnchanged)
	require.Equal(t, RecommendationAction("recommend"), ActionRecommend)
	require.Equal(t, RecommendationAction("remove_cpu_limit_then_reprofile"), ActionRemoveCPULimitThenReprofile)
	require.Equal(t, RecommendationAction("omit_cpu_limit"), ActionOmitCPULimit)
	require.Equal(t, RecommendationConfidence("none"), ConfidenceNone)
	require.Equal(t, RecommendationConfidence("high"), ConfidenceHigh)

	require.Equal(t, "policy_key_mismatch", ReasonPolicyKeyMismatch)
	require.Equal(t, "short_lived_workload", ReasonShortLivedWorkload)
	require.Equal(t, "incomplete_24h_cohort", ReasonIncomplete24HourCohort)
	require.Equal(t, "insufficient_cpu_coverage", ReasonInsufficientCPUCoverage)
	require.Equal(t, "insufficient_memory_coverage", ReasonInsufficientMemoryCoverage)
	require.Equal(t, "insufficient_uncensored_cpu_coverage", ReasonInsufficientUncensoredCPUCoverage)
	require.Equal(t, "invalid_sizing_evidence", ReasonInvalidSizingEvidence)
	require.Equal(t, "missing_current_cpu_request", ReasonMissingCurrentCPURequest)
	require.Equal(t, "missing_current_cpu_limit", ReasonMissingCurrentCPULimit)
	require.Equal(t, "missing_current_memory_request", ReasonMissingCurrentMemoryRequest)
	require.Equal(t, "missing_current_memory_limit", ReasonMissingCurrentMemoryLimit)
	require.Equal(t, "memory_limit_below_required", ReasonMemoryLimitBelowRequired)
	require.Equal(t, "restart_delta_positive", WarningRestartDeltaPositive)
	require.Equal(t, "last_reason_oom_killed", WarningLastReasonOOMKilled)
}

func TestSizingCPUFormulaOrderAndBoundaries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		p95            int64
		currentRequest *int64
		want           int64
	}{
		{name: "factor result just below five millicores", p95: 19, want: 25},
		{name: "factor result at five millicores", p95: 20, want: 25},
		{name: "factor result above five millicores", p95: 21, want: 30},
		{name: "rollout lower bound just below half boundary", currentRequest: sizingInt64(49), want: 25},
		{name: "rollout lower bound at half boundary", currentRequest: sizingInt64(50), want: 25},
		{name: "rollout lower bound above half boundary", currentRequest: sizingInt64(51), want: 30},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			analysis := sizingAnalysis()
			analysis.P95MilliCPU = test.p95
			analysis.PeakMilliCPU = test.p95
			analysis.CurrentRequests.MilliCPU = test.currentRequest
			decision := Recommend(analysis, sizingPolicy())
			require.Empty(t, decision.CPU.BlockedReasons)
			require.Equal(t, int64(25), decision.CPU.ClassFloorMilliCPU)
			require.Equal(t, int64(5), decision.CPU.UsageSafetyNumerator)
			require.Equal(t, int64(4), decision.CPU.UsageSafetyDenominator)
			require.Equal(t, int64(1), decision.CPU.RolloutFloorNumerator)
			require.Equal(t, int64(2), decision.CPU.RolloutFloorDenominator)
			require.NotNil(t, decision.CPU.ProposedRequestMilliCPU)
			require.Equal(t, test.want, *decision.CPU.ProposedRequestMilliCPU)
		})
	}
}

func TestSizingMemoryFormulaOrderAndBoundaries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		p99            int64
		peak           int64
		currentRequest *int64
		wantRequest    int64
		wantLimit      int64
	}{
		{name: "factor result just below sixteen MiB boundary", p99: 80*sizingMiB - 1, wantRequest: 96 * sizingMiB, wantLimit: 144 * sizingMiB},
		{name: "factor result at sixteen MiB boundary", p99: 80 * sizingMiB, wantRequest: 96 * sizingMiB, wantLimit: 144 * sizingMiB},
		{name: "factor result above sixteen MiB boundary", p99: 80*sizingMiB + 1, wantRequest: 112 * sizingMiB, wantLimit: 176 * sizingMiB},
		{name: "peak is an independent floor", peak: 96*sizingMiB + 1, wantRequest: 112 * sizingMiB, wantLimit: 176 * sizingMiB},
		{name: "rollout lower bound just below half boundary", currentRequest: sizingInt64(256*sizingMiB - 1), wantRequest: 128 * sizingMiB, wantLimit: 192 * sizingMiB},
		{name: "rollout lower bound at half boundary", currentRequest: sizingInt64(256 * sizingMiB), wantRequest: 128 * sizingMiB, wantLimit: 192 * sizingMiB},
		{name: "rollout lower bound above half boundary", currentRequest: sizingInt64(256*sizingMiB + 1), wantRequest: 144 * sizingMiB, wantLimit: 224 * sizingMiB},
		{name: "default limit rounds 150 percent up to sixteen MiB", p99: 65 * sizingMiB, wantRequest: 80 * sizingMiB, wantLimit: 128 * sizingMiB},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			analysis := sizingAnalysis()
			analysis.P99MemoryBytes = test.p99
			analysis.PeakMemoryBytes = test.peak
			analysis.CurrentRequests.MemoryBytes = test.currentRequest
			decision := Recommend(analysis, sizingPolicy())
			require.Empty(t, decision.Memory.BlockedReasons)
			require.Equal(t, int64(64*sizingMiB), decision.Memory.ClassFloorBytes)
			require.Equal(t, int64(6), decision.Memory.UsageSafetyNumerator)
			require.Equal(t, int64(5), decision.Memory.UsageSafetyDenominator)
			require.Equal(t, int64(3), decision.Memory.LimitNumerator)
			require.Equal(t, int64(2), decision.Memory.LimitDenominator)
			require.NotNil(t, decision.Memory.ProposedRequestBytes)
			require.NotNil(t, decision.Memory.ProposedLimitBytes)
			require.Equal(t, test.wantRequest, *decision.Memory.ProposedRequestBytes)
			require.Equal(t, test.wantLimit, *decision.Memory.ProposedLimitBytes)
			require.GreaterOrEqual(t, *decision.Memory.ProposedLimitBytes, analysis.PeakMemoryBytes)
		})
	}
}

func TestSizingClassFloorsAndStatefulRetention(t *testing.T) {
	t.Parallel()
	tests := []struct {
		class    string
		cpu      int64
		memory   int64
		stateful bool
	}{
		{class: "lightweight", cpu: 10, memory: 32 * sizingMiB},
		{class: "stateless", cpu: 25, memory: 64 * sizingMiB},
		{class: "control_plane", cpu: 50, memory: 128 * sizingMiB},
		{class: "stateful_unchanged", cpu: 400, memory: 512 * sizingMiB, stateful: true},
	}
	for _, test := range tests {
		test := test
		t.Run(test.class, func(t *testing.T) {
			t.Parallel()
			analysis := sizingAnalysis()
			policy := sizingPolicy()
			policy.ResourceClass = test.class
			if test.stateful {
				analysis.CurrentRequests = Quantity{MilliCPU: sizingInt64(test.cpu), MemoryBytes: sizingInt64(test.memory)}
				analysis.CurrentLimits = Quantity{MilliCPU: sizingInt64(600), MemoryBytes: sizingInt64(768 * sizingMiB)}
				policy.CPULimitPolicy = "unchanged"
				policy.MemoryLimitPolicy = "unchanged"
			}
			decision := Recommend(analysis, policy)
			require.Empty(t, decision.CPU.BlockedReasons)
			require.Empty(t, decision.Memory.BlockedReasons)
			require.Equal(t, test.cpu, *decision.CPU.ProposedRequestMilliCPU)
			require.Equal(t, test.memory, *decision.Memory.ProposedRequestBytes)
		})
	}

	analysis := sizingAnalysis()
	analysis.CurrentRequests = Quantity{}
	policy := sizingPolicy()
	policy.ResourceClass = "stateful_unchanged"
	policy.CPULimitPolicy = "unchanged"
	policy.MemoryLimitPolicy = "unchanged"
	decision := Recommend(analysis, policy)
	require.Contains(t, decision.CPU.BlockedReasons, ReasonMissingCurrentCPURequest)
	require.Contains(t, decision.Memory.BlockedReasons, ReasonMissingCurrentMemoryRequest)
	require.False(t, decision.CPU.RequiresNewCohort)
	require.False(t, decision.Memory.RequiresNewCohort)
	require.Nil(t, decision.CPU.ProposedRequestMilliCPU)
	require.Nil(t, decision.Memory.ProposedRequestBytes)
}

func TestSizingCoverageGatesCPUAndMemoryIndependently(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		cpuSlots      int
		memorySlots   int
		cpuBlocked    bool
		memoryBlocked bool
	}{
		{name: "260 CPU slots blocked while 261 memory slots pass", cpuSlots: 260, memorySlots: 261, cpuBlocked: true},
		{name: "261 CPU slots pass while 260 memory slots blocked", cpuSlots: 261, memorySlots: 260, memoryBlocked: true},
		{name: "exact 261 threshold passes both", cpuSlots: 261, memorySlots: 261},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			analysis := sizingAnalysis()
			analysis.CPUValidSlots = test.cpuSlots
			analysis.CPUUncensoredSlots = test.cpuSlots
			analysis.MemoryValidSlots = test.memorySlots
			decision := Recommend(analysis, sizingPolicy())
			require.Equal(t, test.cpuBlocked, len(decision.CPU.BlockedReasons) != 0)
			require.Equal(t, test.memoryBlocked, len(decision.Memory.BlockedReasons) != 0)
			if test.cpuBlocked {
				require.Equal(t, []string{ReasonInsufficientCPUCoverage}, decision.CPU.BlockedReasons)
				require.Equal(t, int64(25), decision.CPU.ClassFloorMilliCPU)
				require.Nil(t, decision.CPU.ProposedRequestMilliCPU)
				require.True(t, decision.CPU.RequiresNewCohort)
			} else {
				require.False(t, decision.CPU.RequiresNewCohort)
			}
			if test.memoryBlocked {
				require.Equal(t, []string{ReasonInsufficientMemoryCoverage}, decision.Memory.BlockedReasons)
				require.Equal(t, int64(64*sizingMiB), decision.Memory.ClassFloorBytes)
				require.Nil(t, decision.Memory.ProposedRequestBytes)
				require.True(t, decision.Memory.RequiresNewCohort)
				require.NotNil(t, decision.CPU.ProposedRequestMilliCPU)
			} else {
				require.False(t, decision.Memory.RequiresNewCohort)
			}
		})
	}
}

func TestSizingRequiresExactInclusiveUTC24HourCohort(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*ContainerAnalysis)
	}{
		{name: "expected slots too low", mutate: func(analysis *ContainerAnalysis) { analysis.ExpectedSlots = 288 }},
		{name: "window short", mutate: func(analysis *ContainerAnalysis) { analysis.WindowEnd = analysis.WindowEnd.Add(-time.Second) }},
		{name: "window long", mutate: func(analysis *ContainerAnalysis) { analysis.WindowEnd = analysis.WindowEnd.Add(time.Second) }},
		{name: "non UTC start", mutate: func(analysis *ContainerAnalysis) {
			analysis.WindowStart = analysis.WindowStart.In(time.FixedZone("UTC-like", 0))
		}},
		{name: "non UTC end", mutate: func(analysis *ContainerAnalysis) {
			analysis.WindowEnd = analysis.WindowEnd.In(time.FixedZone("UTC-like", 0))
		}},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			analysis := sizingAnalysis()
			test.mutate(&analysis)
			decision := Recommend(analysis, sizingPolicy())
			require.Equal(t, []string{ReasonIncomplete24HourCohort}, decision.CPU.BlockedReasons)
			require.Equal(t, []string{ReasonIncomplete24HourCohort}, decision.Memory.BlockedReasons)
			require.Nil(t, decision.CPU.ProposedRequestMilliCPU)
			require.Nil(t, decision.Memory.ProposedRequestBytes)
			require.True(t, decision.CPU.RequiresNewCohort)
			require.True(t, decision.Memory.RequiresNewCohort)
		})
	}
}

func TestSizingShortLivedAndPolicyMismatchBlockBothResources(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*ContainerAnalysis, *PolicyEntry)
		want   string
	}{
		{name: "short lived", mutate: func(_ *ContainerAnalysis, policy *PolicyEntry) { policy.ShortLived = true }, want: ReasonShortLivedWorkload},
		{name: "key mismatch", mutate: func(_ *ContainerAnalysis, policy *PolicyEntry) { policy.Key.ContainerName = "other" }, want: ReasonPolicyKeyMismatch},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			analysis := sizingAnalysis()
			policy := sizingPolicy()
			test.mutate(&analysis, &policy)
			decision := Recommend(analysis, policy)
			require.Equal(t, analysis.Key, decision.Key)
			require.Equal(t, []string{test.want}, decision.CPU.BlockedReasons)
			require.Equal(t, []string{test.want}, decision.Memory.BlockedReasons)
			require.Nil(t, decision.CPU.ProposedRequestMilliCPU)
			require.Nil(t, decision.CPU.ProposedLimitMilliCPU)
			require.Nil(t, decision.Memory.ProposedRequestBytes)
			require.Nil(t, decision.Memory.ProposedLimitBytes)
			require.False(t, decision.CPU.RequiresNewCohort)
			require.False(t, decision.Memory.RequiresNewCohort)
		})
	}
}

func TestSizingWarningsAreSortedDeduplicatedAndDoNotDisappear(t *testing.T) {
	t.Parallel()
	analysis := sizingAnalysis()
	analysis.RestartDelta = 2
	analysis.LastReasons = []string{"OOMKilled", "Other", "OOMKilled"}
	decision := Recommend(analysis, sizingPolicy())
	want := []string{WarningLastReasonOOMKilled, WarningRestartDeltaPositive}
	require.Equal(t, want, decision.CPU.Warnings)
	require.Equal(t, want, decision.Memory.Warnings)
}

func TestSizingOmitAfterReprofileRequiresUncensoredNewCohort(t *testing.T) {
	t.Parallel()
	limit := int64(100)
	tests := []struct {
		name       string
		limit      *int64
		uncensored int
		wantRemove bool
	}{
		{name: "current limit requires removal", limit: &limit, uncensored: 0, wantRemove: true},
		{name: "mixed censored cohort requires removal", uncensored: 260, wantRemove: true},
		{name: "full uncensored cohort can omit", uncensored: 261},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			analysis := sizingAnalysis()
			analysis.CurrentLimits.MilliCPU = test.limit
			analysis.CPUUncensoredSlots = test.uncensored
			policy := sizingPolicy()
			policy.CPULimitPolicy = "omit_after_reprofile"
			decision := Recommend(analysis, policy)
			if test.wantRemove {
				require.Equal(t, ActionRemoveCPULimitThenReprofile, decision.CPU.Action)
				require.True(t, decision.CPU.RequiresNewCohort)
				require.Nil(t, decision.CPU.ProposedRequestMilliCPU)
				require.Nil(t, decision.CPU.ProposedLimitMilliCPU)
				require.Equal(t, []string{ReasonInsufficientUncensoredCPUCoverage}, decision.CPU.BlockedReasons)
				return
			}
			require.Equal(t, ActionOmitCPULimit, decision.CPU.Action)
			require.False(t, decision.CPU.RequiresNewCohort)
			require.Empty(t, decision.CPU.BlockedReasons)
			require.NotNil(t, decision.CPU.ProposedRequestMilliCPU)
			require.Nil(t, decision.CPU.ProposedLimitMilliCPU)
		})
	}

	analysis := sizingAnalysis()
	analysis.CPUValidSlots = 260
	analysis.CPUUncensoredSlots = 260
	policy := sizingPolicy()
	policy.CPULimitPolicy = "omit_after_reprofile"
	decision := Recommend(analysis, policy)
	require.Equal(t, ActionRemoveCPULimitThenReprofile, decision.CPU.Action)
	require.True(t, decision.CPU.RequiresNewCohort)
	require.Equal(t, []string{ReasonInsufficientCPUCoverage, ReasonInsufficientUncensoredCPUCoverage}, decision.CPU.BlockedReasons)
	require.Nil(t, decision.CPU.ProposedRequestMilliCPU)
	require.Nil(t, decision.CPU.ProposedLimitMilliCPU)
}

func TestSizingBoundedCPUNeverLowersCensoredRequestOrLimit(t *testing.T) {
	t.Parallel()
	request, limit := int64(500), int64(900)
	analysis := sizingAnalysis()
	analysis.CurrentRequests.MilliCPU = &request
	analysis.CurrentLimits.MilliCPU = &limit
	analysis.CPUUncensoredSlots = 0
	analysis.P95MilliCPU = 20
	analysis.PeakMilliCPU = 30
	decision := Recommend(analysis, sizingPolicy())
	require.Empty(t, decision.CPU.BlockedReasons)
	require.Equal(t, request, *decision.CPU.ProposedRequestMilliCPU)
	require.Equal(t, limit, *decision.CPU.ProposedLimitMilliCPU)

	analysis.CurrentRequests.MilliCPU = nil
	analysis.CurrentLimits.MilliCPU = nil
	analysis.CPUUncensoredSlots = analysis.CPUValidSlots
	analysis.P95MilliCPU = 21
	analysis.PeakMilliCPU = 41
	decision = Recommend(analysis, sizingPolicy())
	require.Equal(t, int64(30), *decision.CPU.ProposedRequestMilliCPU)
	require.Equal(t, int64(55), *decision.CPU.ProposedLimitMilliCPU)
	require.Nil(t, decision.CPU.CurrentRequestMilliCPU)
	require.Nil(t, decision.CPU.CurrentLimitMilliCPU)

	zero := int64(0)
	analysis.CurrentRequests.MilliCPU = &zero
	decision = Recommend(analysis, sizingPolicy())
	require.NotNil(t, decision.CPU.CurrentRequestMilliCPU, "explicit zero is present")
	require.Equal(t, int64(30), *decision.CPU.ProposedRequestMilliCPU, "an absent or zero request may be increased from zero reservation")
}

func TestSizingUnchangedCPURetainsExactValuesOrBlocks(t *testing.T) {
	t.Parallel()
	request, limit := int64(200), int64(300)
	analysis := sizingAnalysis()
	analysis.CurrentRequests.MilliCPU = &request
	analysis.CurrentLimits.MilliCPU = &limit
	policy := sizingPolicy()
	policy.CPULimitPolicy = "unchanged"
	decision := Recommend(analysis, policy)
	require.Empty(t, decision.CPU.BlockedReasons)
	require.Equal(t, request, *decision.CPU.ProposedRequestMilliCPU)
	require.Equal(t, limit, *decision.CPU.ProposedLimitMilliCPU)
	require.Equal(t, ActionUnchanged, decision.CPU.Action)

	analysis.CurrentRequests.MilliCPU = nil
	analysis.CurrentLimits.MilliCPU = nil
	decision = Recommend(analysis, policy)
	require.Equal(t, []string{ReasonMissingCurrentCPULimit, ReasonMissingCurrentCPURequest}, decision.CPU.BlockedReasons)
	require.False(t, decision.CPU.RequiresNewCohort)
	require.Nil(t, decision.CPU.ProposedRequestMilliCPU)
	require.Nil(t, decision.CPU.ProposedLimitMilliCPU)
}

func TestSizingMemoryLimitPolicies(t *testing.T) {
	t.Parallel()
	t.Run("exception rounds reviewed bytes and enforces request and peak", func(t *testing.T) {
		t.Parallel()
		for _, test := range []struct {
			name string
			in   int64
			want int64
		}{
			{name: "below", in: 96*sizingMiB - 1, want: 96 * sizingMiB},
			{name: "at", in: 96 * sizingMiB, want: 96 * sizingMiB},
			{name: "above", in: 96*sizingMiB + 1, want: 112 * sizingMiB},
		} {
			test := test
			t.Run(test.name, func(t *testing.T) {
				analysis := sizingAnalysis()
				policy := sizingPolicy()
				policy.MemoryLimitPolicy = "exception"
				policy.MemoryLimitExceptionBytes = &test.in
				policy.MemoryLimitExceptionReason = "reviewed vendor ceiling"
				decision := Recommend(analysis, policy)
				require.Empty(t, decision.Memory.BlockedReasons)
				require.Equal(t, test.want, *decision.Memory.ProposedLimitBytes)
			})
		}

		tooLow := int64(64 * sizingMiB)
		analysis := sizingAnalysis()
		analysis.PeakMemoryBytes = 80 * sizingMiB
		policy := sizingPolicy()
		policy.MemoryLimitPolicy = "exception"
		policy.MemoryLimitExceptionBytes = &tooLow
		policy.MemoryLimitExceptionReason = "reviewed vendor ceiling"
		decision := Recommend(analysis, policy)
		require.Equal(t, []string{ReasonMemoryLimitBelowRequired}, decision.Memory.BlockedReasons)
		require.False(t, decision.Memory.RequiresNewCohort)
		require.Nil(t, decision.Memory.ProposedRequestBytes)
		require.Nil(t, decision.Memory.ProposedLimitBytes)
	})

	t.Run("unchanged retains valid limit and blocks absent or undersized limit", func(t *testing.T) {
		t.Parallel()
		limit := int64(128 * sizingMiB)
		analysis := sizingAnalysis()
		analysis.CurrentLimits.MemoryBytes = &limit
		policy := sizingPolicy()
		policy.MemoryLimitPolicy = "unchanged"
		decision := Recommend(analysis, policy)
		require.Empty(t, decision.Memory.BlockedReasons)
		require.Equal(t, limit, *decision.Memory.ProposedLimitBytes)

		analysis.CurrentLimits.MemoryBytes = nil
		decision = Recommend(analysis, policy)
		require.Equal(t, []string{ReasonMissingCurrentMemoryLimit}, decision.Memory.BlockedReasons)
		require.False(t, decision.Memory.RequiresNewCohort)
		require.Nil(t, decision.Memory.ProposedRequestBytes)

		limit = 64 * sizingMiB
		analysis.CurrentLimits.MemoryBytes = &limit
		analysis.PeakMemoryBytes = 65 * sizingMiB
		decision = Recommend(analysis, policy)
		require.Equal(t, []string{ReasonMemoryLimitBelowRequired}, decision.Memory.BlockedReasons)
		require.False(t, decision.Memory.RequiresNewCohort)
		require.Nil(t, decision.Memory.ProposedLimitBytes)
	})
}

func TestSizingUnchangedMemoryActionReflectsWholeDecision(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		resourceClass  string
		currentRequest *int64
		currentLimit   int64
		p99            int64
		peak           int64
		wantRequest    int64
		wantAction     RecommendationAction
		wantBlocked    bool
	}{
		{name: "stateful exact request and limit", resourceClass: "stateful_unchanged", currentRequest: sizingInt64(512 * sizingMiB), currentLimit: 768 * sizingMiB, wantRequest: 512 * sizingMiB, wantAction: ActionUnchanged},
		{name: "stateless absent request is added", resourceClass: "stateless", currentLimit: 128 * sizingMiB, wantRequest: 64 * sizingMiB, wantAction: ActionRecommend},
		{name: "control plane absent request is added", resourceClass: "control_plane", currentLimit: 256 * sizingMiB, wantRequest: 128 * sizingMiB, wantAction: ActionRecommend},
		{name: "request decreases", resourceClass: "stateless", currentRequest: sizingInt64(256 * sizingMiB), currentLimit: 256 * sizingMiB, wantRequest: 128 * sizingMiB, wantAction: ActionRecommend},
		{name: "request increases", resourceClass: "stateless", currentRequest: sizingInt64(32 * sizingMiB), currentLimit: 128 * sizingMiB, p99: 80 * sizingMiB, wantRequest: 96 * sizingMiB, wantAction: ActionRecommend},
		{name: "explicit zero differs from recommended request", resourceClass: "stateless", currentRequest: sizingInt64(0), currentLimit: 128 * sizingMiB, wantRequest: 64 * sizingMiB, wantAction: ActionRecommend},
		{name: "stateless exact request and limit", resourceClass: "stateless", currentRequest: sizingInt64(64 * sizingMiB), currentLimit: 128 * sizingMiB, wantRequest: 64 * sizingMiB, wantAction: ActionUnchanged},
		{name: "retained limit below request remains blocked", resourceClass: "stateless", currentRequest: sizingInt64(32 * sizingMiB), currentLimit: 64 * sizingMiB, p99: 80 * sizingMiB, wantBlocked: true, wantAction: ActionBlocked},
		{name: "retained limit below peak remains blocked", resourceClass: "stateful_unchanged", currentRequest: sizingInt64(64 * sizingMiB), currentLimit: 80 * sizingMiB, peak: 96 * sizingMiB, wantBlocked: true, wantAction: ActionBlocked},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			analysis := sizingAnalysis()
			analysis.CurrentRequests.MemoryBytes = test.currentRequest
			analysis.CurrentLimits.MemoryBytes = sizingInt64(test.currentLimit)
			analysis.P99MemoryBytes = test.p99
			analysis.PeakMemoryBytes = test.peak
			policy := sizingPolicy()
			policy.ResourceClass = test.resourceClass
			policy.MemoryLimitPolicy = "unchanged"
			decision := Recommend(analysis, policy)
			require.Equal(t, test.wantAction, decision.Memory.Action)
			if test.wantBlocked {
				require.Equal(t, []string{ReasonMemoryLimitBelowRequired}, decision.Memory.BlockedReasons)
				require.Equal(t, ConfidenceNone, decision.Memory.Confidence)
				require.Nil(t, decision.Memory.ProposedRequestBytes)
				require.Nil(t, decision.Memory.ProposedLimitBytes)
				return
			}
			require.Empty(t, decision.Memory.BlockedReasons)
			require.Equal(t, ConfidenceHigh, decision.Memory.Confidence)
			require.Equal(t, test.wantRequest, *decision.Memory.ProposedRequestBytes)
			require.Equal(t, test.currentLimit, *decision.Memory.ProposedLimitBytes)
		})
	}
}

func TestSizingInvalidAndOverflowEvidenceBlocksOnlyItsDimension(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                 string
		mutate               func(*ContainerAnalysis, *PolicyEntry)
		cpuBlocked           bool
		memoryBlocked        bool
		cpuRequiresCohort    bool
		memoryRequiresCohort bool
	}{
		{name: "negative CPU percentile", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) { analysis.P95MilliCPU = -1 }, cpuBlocked: true, cpuRequiresCohort: true},
		{name: "negative CPU valid slots", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) { analysis.CPUValidSlots = -1 }, cpuBlocked: true, cpuRequiresCohort: true},
		{name: "uncensored CPU exceeds valid slots", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) {
			analysis.CPUUncensoredSlots = analysis.CPUValidSlots + 1
		}, cpuBlocked: true, cpuRequiresCohort: true},
		{name: "negative memory peak", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) { analysis.PeakMemoryBytes = -1 }, memoryBlocked: true, memoryRequiresCohort: true},
		{name: "negative memory valid slots", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) { analysis.MemoryValidSlots = -1 }, memoryBlocked: true, memoryRequiresCohort: true},
		{name: "negative current CPU request", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) { analysis.CurrentRequests.MilliCPU = sizingInt64(-1) }, cpuBlocked: true},
		{name: "negative current CPU limit", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) { analysis.CurrentLimits.MilliCPU = sizingInt64(-1) }, cpuBlocked: true},
		{name: "negative current memory request", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) {
			analysis.CurrentRequests.MemoryBytes = sizingInt64(-1)
		}, memoryBlocked: true},
		{name: "negative current memory limit", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) {
			analysis.CurrentLimits.MemoryBytes = sizingInt64(-1)
		}, memoryBlocked: true},
		{name: "CPU safety factor overflow", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) { analysis.P95MilliCPU = math.MaxInt64 }, cpuBlocked: true, cpuRequiresCohort: true},
		{name: "memory safety factor overflow", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) { analysis.P99MemoryBytes = math.MaxInt64 }, memoryBlocked: true, memoryRequiresCohort: true},
		{name: "memory rounding overflow", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) { analysis.PeakMemoryBytes = math.MaxInt64 }, memoryBlocked: true, memoryRequiresCohort: true},
		{name: "invalid CPU policy", mutate: func(_ *ContainerAnalysis, policy *PolicyEntry) { policy.CPULimitPolicy = "invalid" }, cpuBlocked: true},
		{name: "invalid memory policy", mutate: func(_ *ContainerAnalysis, policy *PolicyEntry) { policy.MemoryLimitPolicy = "invalid" }, memoryBlocked: true},
		{name: "missing memory exception", mutate: func(_ *ContainerAnalysis, policy *PolicyEntry) { policy.MemoryLimitPolicy = "exception" }, memoryBlocked: true},
		{name: "zero memory exception", mutate: func(_ *ContainerAnalysis, policy *PolicyEntry) {
			policy.MemoryLimitPolicy = "exception"
			policy.MemoryLimitExceptionBytes = sizingInt64(0)
			policy.MemoryLimitExceptionReason = "reviewed ceiling"
		}, memoryBlocked: true},
		{name: "exception rounding overflow", mutate: func(_ *ContainerAnalysis, policy *PolicyEntry) {
			policy.MemoryLimitPolicy = "exception"
			policy.MemoryLimitExceptionBytes = sizingInt64(math.MaxInt64)
			policy.MemoryLimitExceptionReason = "reviewed ceiling"
		}, memoryBlocked: true},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			analysis := sizingAnalysis()
			policy := sizingPolicy()
			test.mutate(&analysis, &policy)
			decision := Recommend(analysis, policy)
			require.Equal(t, test.cpuBlocked, len(decision.CPU.BlockedReasons) != 0)
			require.Equal(t, test.memoryBlocked, len(decision.Memory.BlockedReasons) != 0)
			require.Equal(t, test.cpuRequiresCohort, decision.CPU.RequiresNewCohort)
			require.Equal(t, test.memoryRequiresCohort, decision.Memory.RequiresNewCohort)
			if test.cpuBlocked {
				require.Nil(t, decision.CPU.ProposedRequestMilliCPU)
				require.Nil(t, decision.CPU.ProposedLimitMilliCPU)
			} else {
				require.NotNil(t, decision.CPU.ProposedRequestMilliCPU)
				require.NotNil(t, decision.CPU.ProposedLimitMilliCPU)
			}
			if test.memoryBlocked {
				require.Nil(t, decision.Memory.ProposedRequestBytes)
				require.Nil(t, decision.Memory.ProposedLimitBytes)
			} else {
				require.NotNil(t, decision.Memory.ProposedRequestBytes)
				require.NotNil(t, decision.Memory.ProposedLimitBytes)
			}
		})
	}
}

func TestSizingSharedInvalidStateBlocksBothWithCorrectCohortRequirement(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name              string
		mutate            func(*ContainerAnalysis, *PolicyEntry)
		requiresNewCohort bool
	}{
		{name: "invalid resource class", mutate: func(_ *ContainerAnalysis, policy *PolicyEntry) { policy.ResourceClass = "invalid" }},
		{name: "negative restart delta", mutate: func(analysis *ContainerAnalysis, _ *PolicyEntry) { analysis.RestartDelta = -1 }, requiresNewCohort: true},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			analysis := sizingAnalysis()
			policy := sizingPolicy()
			test.mutate(&analysis, &policy)
			decision := Recommend(analysis, policy)
			require.Equal(t, []string{ReasonInvalidSizingEvidence}, decision.CPU.BlockedReasons)
			require.Equal(t, []string{ReasonInvalidSizingEvidence}, decision.Memory.BlockedReasons)
			require.Equal(t, test.requiresNewCohort, decision.CPU.RequiresNewCohort)
			require.Equal(t, test.requiresNewCohort, decision.Memory.RequiresNewCohort)
			require.Nil(t, decision.CPU.ProposedRequestMilliCPU)
			require.Nil(t, decision.Memory.ProposedRequestBytes)
		})
	}
}

func TestSizingUnderRequestedWorkloadIncreasesBeforeConsolidation(t *testing.T) {
	t.Parallel()
	cpu, memory := int64(5), int64(16*sizingMiB)
	analysis := sizingAnalysis()
	analysis.CurrentRequests = Quantity{MilliCPU: &cpu, MemoryBytes: &memory}
	analysis.P95MilliCPU = 100
	analysis.PeakMilliCPU = 130
	analysis.P99MemoryBytes = 200 * sizingMiB
	analysis.PeakMemoryBytes = 300 * sizingMiB
	decision := Recommend(analysis, sizingPolicy())
	require.Greater(t, *decision.CPU.ProposedRequestMilliCPU, cpu)
	require.Greater(t, *decision.Memory.ProposedRequestBytes, memory)
	require.Equal(t, ActionRecommend, decision.CPU.Action)
	require.Equal(t, ActionRecommend, decision.Memory.Action)
}

func sizingAnalysis() ContainerAnalysis {
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	return ContainerAnalysis{
		Key:         PolicyKey{Namespace: "apps", ControllerKind: "Deployment", ControllerName: "api", ContainerName: "api", ContainerType: "app"},
		WindowStart: start, WindowEnd: start.Add(24 * time.Hour), ExpectedSlots: 289,
		CPUValidSlots: 261, CPUUncensoredSlots: 261, MemoryValidSlots: 261,
	}
}

func sizingPolicy() PolicyEntry {
	return PolicyEntry{
		Key: sizingAnalysis().Key, ResourceClass: "stateless", PlacementClass: "selective_shared",
		CPULimitPolicy: "bounded", MemoryLimitPolicy: "default_150", Risk: "low", RiskRationale: "replicated",
		OwnerKind: "source", OwnerRepository: "https://github.com/example/paprika", OwnerPath: "deploy/api",
	}
}

func sizingInt64(value int64) *int64 { return &value }

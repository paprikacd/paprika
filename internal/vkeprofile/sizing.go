package vkeprofile

import (
	"math"
	"slices"
	"time"
)

const (
	bytesPerMiB           int64 = 1024 * 1024
	cpuRoundingMilliCPU         = 5
	memoryRoundingBytes         = 16 * bytesPerMiB
	requiredEvidenceSlots       = 261
	requiredExpectedSlots       = 289
)

type RecommendationAction string

const (
	ActionBlocked                     RecommendationAction = "blocked"
	ActionUnchanged                   RecommendationAction = "unchanged"
	ActionRecommend                   RecommendationAction = "recommend"
	ActionRemoveCPULimitThenReprofile RecommendationAction = "remove_cpu_limit_then_reprofile"
	ActionOmitCPULimit                RecommendationAction = "omit_cpu_limit"
)

type RecommendationConfidence string

const (
	ConfidenceNone RecommendationConfidence = "none"
	ConfidenceHigh RecommendationConfidence = "high"
)

const (
	ReasonPolicyKeyMismatch                 = "policy_key_mismatch"
	ReasonShortLivedWorkload                = "short_lived_workload"
	ReasonIncomplete24HourCohort            = "incomplete_24h_cohort"
	ReasonInsufficientCPUCoverage           = "insufficient_cpu_coverage"
	ReasonInsufficientMemoryCoverage        = "insufficient_memory_coverage"
	ReasonInsufficientUncensoredCPUCoverage = "insufficient_uncensored_cpu_coverage"
	ReasonInvalidSizingEvidence             = "invalid_sizing_evidence"
	ReasonMissingCurrentCPURequest          = "missing_current_cpu_request"
	ReasonMissingCurrentCPULimit            = "missing_current_cpu_limit"
	ReasonMissingCurrentMemoryRequest       = "missing_current_memory_request"
	ReasonMissingCurrentMemoryLimit         = "missing_current_memory_limit"
	ReasonMemoryLimitBelowRequired          = "memory_limit_below_required"
	WarningRestartDeltaPositive             = "restart_delta_positive"
	WarningLastReasonOOMKilled              = "last_reason_oom_killed"
)

type CPUDecision struct {
	CurrentRequestMilliCPU  *int64
	CurrentLimitMilliCPU    *int64
	ObservedP95MilliCPU     *int64
	ObservedPeakMilliCPU    *int64
	ProposedRequestMilliCPU *int64
	ProposedLimitMilliCPU   *int64
	ClassFloorMilliCPU      int64
	UsageSafetyNumerator    int64
	UsageSafetyDenominator  int64
	RolloutFloorNumerator   int64
	RolloutFloorDenominator int64
	Action                  RecommendationAction
	Confidence              RecommendationConfidence
	BlockedReasons          []string
	Warnings                []string
	RequiresNewCohort       bool
}

type MemoryDecision struct {
	CurrentRequestBytes     *int64
	CurrentLimitBytes       *int64
	ObservedP99Bytes        *int64
	ObservedPeakBytes       *int64
	ProposedRequestBytes    *int64
	ProposedLimitBytes      *int64
	ClassFloorBytes         int64
	UsageSafetyNumerator    int64
	UsageSafetyDenominator  int64
	RolloutFloorNumerator   int64
	RolloutFloorDenominator int64
	LimitNumerator          int64
	LimitDenominator        int64
	Action                  RecommendationAction
	Confidence              RecommendationConfidence
	BlockedReasons          []string
	Warnings                []string
	RequiresNewCohort       bool
}

type Decision struct {
	Key    PolicyKey
	CPU    CPUDecision
	Memory MemoryDecision
}

// Recommend turns a validated analysis cohort and its exact reviewed policy
// into a fail-closed sizing decision. It performs no I/O.
//
//nolint:gocritic // The approved public API intentionally accepts the immutable analysis by value.
func Recommend(analysis ContainerAnalysis, policy PolicyEntry) Decision {
	warnings := sizingWarnings(&analysis)
	decision := newDecision(&analysis, warnings)
	if blockSharedSizingFault(&decision, &analysis, &policy) {
		return decision
	}
	evaluateCPUDecision(&decision.CPU, &analysis, &policy)
	evaluateMemoryDecision(&decision.Memory, &analysis, &policy)
	return decision
}

func evaluateCPUDecision(decision *CPUDecision, analysis *ContainerAnalysis, policy *PolicyEntry) {
	if invalidCPUConfiguration(analysis, policy) {
		blockCPU(decision, ReasonInvalidSizingEvidence)
	} else if invalidCPUEvidence(analysis) {
		blockCPU(decision, ReasonInvalidSizingEvidence)
		decision.RequiresNewCohort = true
	} else if analysis.CPUValidSlots < requiredEvidenceSlots {
		blockCPU(decision, ReasonInsufficientCPUCoverage)
		decision.RequiresNewCohort = true
		if policy.CPULimitPolicy == "omit_after_reprofile" {
			blockCPU(decision, ReasonInsufficientUncensoredCPUCoverage)
			decision.Action = ActionRemoveCPULimitThenReprofile
		}
	} else {
		recommendCPU(decision, analysis, policy)
	}
}

func evaluateMemoryDecision(decision *MemoryDecision, analysis *ContainerAnalysis, policy *PolicyEntry) {
	_, memoryFloor, _ := resourceClassFloors(policy.ResourceClass)
	if invalidMemoryConfiguration(analysis, policy) {
		blockMemory(decision, ReasonInvalidSizingEvidence)
	} else if invalidMemoryEvidence(analysis, policy, memoryFloor) {
		blockMemory(decision, ReasonInvalidSizingEvidence)
		decision.RequiresNewCohort = true
	} else if analysis.MemoryValidSlots < requiredEvidenceSlots {
		blockMemory(decision, ReasonInsufficientMemoryCoverage)
		decision.RequiresNewCohort = true
	} else {
		recommendMemory(decision, analysis, policy)
	}
}

func blockSharedSizingFault(decision *Decision, analysis *ContainerAnalysis, policy *PolicyEntry) bool {
	if analysis.Key != policy.Key {
		blockBoth(decision, ReasonPolicyKeyMismatch)
		return true
	}
	cpuFloor, memoryFloor, validClass := resourceClassFloors(policy.ResourceClass)
	if !validClass {
		blockBoth(decision, ReasonInvalidSizingEvidence)
		return true
	}
	decision.CPU.ClassFloorMilliCPU = cpuFloor
	decision.Memory.ClassFloorBytes = memoryFloor
	if policy.ShortLived {
		blockBoth(decision, ReasonShortLivedWorkload)
		return true
	}
	if analysis.RestartDelta < 0 {
		blockBoth(decision, ReasonInvalidSizingEvidence)
		markBothForNewCohort(decision)
		return true
	}
	if !complete24HourCohort(analysis) {
		blockBoth(decision, ReasonIncomplete24HourCohort)
		markBothForNewCohort(decision)
		return true
	}
	return false
}

func newDecision(analysis *ContainerAnalysis, warnings []string) Decision {
	p95, cpuPeak := analysis.P95MilliCPU, analysis.PeakMilliCPU
	p99, memoryPeak := analysis.P99MemoryBytes, analysis.PeakMemoryBytes
	return Decision{
		Key: analysis.Key,
		CPU: CPUDecision{
			CurrentRequestMilliCPU: cloneInt64(analysis.CurrentRequests.MilliCPU),
			CurrentLimitMilliCPU:   cloneInt64(analysis.CurrentLimits.MilliCPU),
			ObservedP95MilliCPU:    &p95, ObservedPeakMilliCPU: &cpuPeak,
			UsageSafetyNumerator: 5, UsageSafetyDenominator: 4,
			RolloutFloorNumerator: 1, RolloutFloorDenominator: 2,
			Action: ActionBlocked, Confidence: ConfidenceNone, Warnings: slices.Clone(warnings),
		},
		Memory: MemoryDecision{
			CurrentRequestBytes: cloneInt64(analysis.CurrentRequests.MemoryBytes),
			CurrentLimitBytes:   cloneInt64(analysis.CurrentLimits.MemoryBytes),
			ObservedP99Bytes:    &p99, ObservedPeakBytes: &memoryPeak,
			UsageSafetyNumerator: 6, UsageSafetyDenominator: 5,
			RolloutFloorNumerator: 1, RolloutFloorDenominator: 2,
			LimitNumerator: 3, LimitDenominator: 2,
			Action: ActionBlocked, Confidence: ConfidenceNone, Warnings: slices.Clone(warnings),
		},
	}
}

func complete24HourCohort(analysis *ContainerAnalysis) bool {
	return analysis.ExpectedSlots == requiredExpectedSlots &&
		analysis.WindowStart.Location() == time.UTC && analysis.WindowEnd.Location() == time.UTC &&
		analysis.WindowEnd.Sub(analysis.WindowStart) == 24*time.Hour
}

func invalidCPUConfiguration(analysis *ContainerAnalysis, policy *PolicyEntry) bool {
	return negativeQuantity(analysis.CurrentRequests.MilliCPU) || negativeQuantity(analysis.CurrentLimits.MilliCPU) ||
		!oneOf(policy.CPULimitPolicy, "omit_after_reprofile", "bounded", "unchanged")
}

func invalidCPUEvidence(analysis *ContainerAnalysis) bool {
	if analysis.CPUValidSlots < 0 || analysis.CPUUncensoredSlots < 0 ||
		analysis.CPUUncensoredSlots > analysis.CPUValidSlots ||
		analysis.P95MilliCPU < 0 || analysis.PeakMilliCPU < 0 {
		return true
	}
	request, requestOK := ceilRatio(analysis.P95MilliCPU, 5, 4)
	if requestOK {
		_, requestOK = roundUp(request, cpuRoundingMilliCPU)
	}
	limit, limitOK := ceilRatio(analysis.PeakMilliCPU, 5, 4)
	if limitOK {
		_, limitOK = roundUp(limit, cpuRoundingMilliCPU)
	}
	return !requestOK || !limitOK
}

func invalidMemoryConfiguration(analysis *ContainerAnalysis, policy *PolicyEntry) bool {
	if negativeQuantity(analysis.CurrentRequests.MemoryBytes) || negativeQuantity(analysis.CurrentLimits.MemoryBytes) ||
		!oneOf(policy.MemoryLimitPolicy, "default_150", "exception", "unchanged") {
		return true
	}
	if err := validateMemoryPolicy(policy); err != nil {
		return true
	}
	if policy.MemoryLimitExceptionBytes != nil {
		_, ok := roundUp(*policy.MemoryLimitExceptionBytes, memoryRoundingBytes)
		return !ok
	}
	return false
}

func invalidMemoryEvidence(analysis *ContainerAnalysis, policy *PolicyEntry, classFloor int64) bool {
	if analysis.MemoryValidSlots < 0 || analysis.P99MemoryBytes < 0 || analysis.PeakMemoryBytes < 0 {
		return true
	}
	usageFloor, ok := ceilRatio(analysis.P99MemoryBytes, 6, 5)
	if !ok {
		return true
	}
	request, ok := roundUp(max(classFloor, analysis.PeakMemoryBytes, usageFloor), memoryRoundingBytes)
	if !ok || policy.MemoryLimitPolicy != "default_150" {
		return !ok
	}
	limit, ok := ceilRatio(request, 3, 2)
	if ok {
		_, ok = roundUp(limit, memoryRoundingBytes)
	}
	return !ok
}

func negativeQuantity(value *int64) bool {
	return value != nil && *value < 0
}

func recommendCPU(decision *CPUDecision, analysis *ContainerAnalysis, policy *PolicyEntry) {
	classFloor, _, _ := resourceClassFloors(policy.ResourceClass)
	decision.ClassFloorMilliCPU = classFloor

	switch policy.CPULimitPolicy {
	case "omit_after_reprofile":
		recommendOmittedCPU(decision, analysis, policy, classFloor)
	case "unchanged":
		recommendUnchangedCPU(decision, analysis)
	case "bounded":
		recommendBoundedCPU(decision, analysis, policy, classFloor)
	default:
		blockCPU(decision, ReasonInvalidSizingEvidence)
	}
}

func recommendOmittedCPU(decision *CPUDecision, analysis *ContainerAnalysis, policy *PolicyEntry, classFloor int64) {
	if analysis.CurrentLimits.MilliCPU != nil || analysis.CPUUncensoredSlots < analysis.CPUValidSlots ||
		analysis.CPUUncensoredSlots < requiredEvidenceSlots {
		blockCPU(decision, ReasonInsufficientUncensoredCPUCoverage)
		decision.Action = ActionRemoveCPULimitThenReprofile
		decision.RequiresNewCohort = true
		return
	}
	request, ok := cpuRequest(analysis, classFloor, policy.ResourceClass == "stateful_unchanged")
	if !ok {
		blockCPU(decision, ReasonInvalidSizingEvidence)
		return
	}
	decision.ProposedRequestMilliCPU = &request
	decision.Confidence = ConfidenceHigh
	decision.Action = ActionOmitCPULimit
}

func recommendUnchangedCPU(decision *CPUDecision, analysis *ContainerAnalysis) {
	if analysis.CurrentRequests.MilliCPU == nil {
		decision.BlockedReasons = append(decision.BlockedReasons, ReasonMissingCurrentCPURequest)
	}
	if analysis.CurrentLimits.MilliCPU == nil {
		decision.BlockedReasons = append(decision.BlockedReasons, ReasonMissingCurrentCPULimit)
	}
	if len(decision.BlockedReasons) != 0 {
		blockCPU(decision, decision.BlockedReasons...)
		return
	}
	decision.ProposedRequestMilliCPU = cloneInt64(analysis.CurrentRequests.MilliCPU)
	decision.ProposedLimitMilliCPU = cloneInt64(analysis.CurrentLimits.MilliCPU)
	decision.Action = ActionUnchanged
	decision.Confidence = ConfidenceHigh
}

func recommendBoundedCPU(decision *CPUDecision, analysis *ContainerAnalysis, policy *PolicyEntry, classFloor int64) {
	request, ok := cpuRequest(analysis, classFloor, policy.ResourceClass == "stateful_unchanged")
	if !ok {
		blockCPU(decision, ReasonInvalidSizingEvidence)
		return
	}
	censored := analysis.CPUUncensoredSlots < analysis.CPUValidSlots || analysis.CurrentLimits.MilliCPU != nil
	if censored && analysis.CurrentRequests.MilliCPU != nil {
		request = max(request, *analysis.CurrentRequests.MilliCPU)
	}
	limit, limitOK := boundedCPULimit(analysis, request, censored)
	if !limitOK {
		blockCPU(decision, ReasonInvalidSizingEvidence)
		return
	}
	decision.ProposedRequestMilliCPU = &request
	decision.ProposedLimitMilliCPU = &limit
	decision.Confidence = ConfidenceHigh
	decision.Action = ActionRecommend
}

func cpuRequest(analysis *ContainerAnalysis, classFloor int64, retain bool) (int64, bool) {
	if retain {
		if analysis.CurrentRequests.MilliCPU == nil {
			return 0, false
		}
		return *analysis.CurrentRequests.MilliCPU, true
	}
	usageFloor, ok := ceilRatio(analysis.P95MilliCPU, 5, 4)
	if !ok {
		return 0, false
	}
	request := max(classFloor, usageFloor)
	if analysis.CurrentRequests.MilliCPU != nil {
		rolloutFloor, halfOK := ceilRatio(*analysis.CurrentRequests.MilliCPU, 1, 2)
		if !halfOK {
			return 0, false
		}
		request = max(request, rolloutFloor)
	}
	return roundUp(request, cpuRoundingMilliCPU)
}

func boundedCPULimit(analysis *ContainerAnalysis, request int64, censored bool) (int64, bool) {
	peakLimit, ok := ceilRatio(analysis.PeakMilliCPU, 5, 4)
	if !ok {
		return 0, false
	}
	peakLimit, ok = roundUp(peakLimit, cpuRoundingMilliCPU)
	if !ok {
		return 0, false
	}
	limit := max(request, peakLimit)
	if censored && analysis.CurrentLimits.MilliCPU != nil {
		limit = max(limit, *analysis.CurrentLimits.MilliCPU)
	}
	return limit, true
}

func recommendMemory(decision *MemoryDecision, analysis *ContainerAnalysis, policy *PolicyEntry) {
	_, classFloor, _ := resourceClassFloors(policy.ResourceClass)
	decision.ClassFloorBytes = classFloor
	request, ok := memoryRequest(analysis, classFloor, policy.ResourceClass == "stateful_unchanged")
	if !ok {
		reason := ReasonInvalidSizingEvidence
		if policy.ResourceClass == "stateful_unchanged" && analysis.CurrentRequests.MemoryBytes == nil {
			reason = ReasonMissingCurrentMemoryRequest
		}
		blockMemory(decision, reason)
		return
	}

	limit, ok, reason := memoryLimit(analysis, policy, request)
	if !ok {
		blockMemory(decision, reason)
		return
	}
	decision.ProposedRequestBytes = &request
	decision.ProposedLimitBytes = &limit
	decision.Confidence = ConfidenceHigh
	if policy.MemoryLimitPolicy == "unchanged" && memoryValuesUnchanged(analysis, request, limit) {
		decision.Action = ActionUnchanged
	} else {
		decision.Action = ActionRecommend
	}
}

func memoryValuesUnchanged(analysis *ContainerAnalysis, request, limit int64) bool {
	return analysis.CurrentRequests.MemoryBytes != nil && analysis.CurrentLimits.MemoryBytes != nil &&
		*analysis.CurrentRequests.MemoryBytes == request && *analysis.CurrentLimits.MemoryBytes == limit
}

func memoryRequest(analysis *ContainerAnalysis, classFloor int64, retain bool) (int64, bool) {
	if retain {
		if analysis.CurrentRequests.MemoryBytes == nil {
			return 0, false
		}
		return *analysis.CurrentRequests.MemoryBytes, true
	}
	usageFloor, ok := ceilRatio(analysis.P99MemoryBytes, 6, 5)
	if !ok {
		return 0, false
	}
	request := max(classFloor, analysis.PeakMemoryBytes, usageFloor)
	if analysis.CurrentRequests.MemoryBytes != nil {
		rolloutFloor, halfOK := ceilRatio(*analysis.CurrentRequests.MemoryBytes, 1, 2)
		if !halfOK {
			return 0, false
		}
		request = max(request, rolloutFloor)
	}
	return roundUp(request, memoryRoundingBytes)
}

func memoryLimit(analysis *ContainerAnalysis, policy *PolicyEntry, request int64) (limit int64, valid bool, reason string) {
	var ok bool
	switch policy.MemoryLimitPolicy {
	case "default_150":
		limit, ok = ceilRatio(request, 3, 2)
		if ok {
			limit, ok = roundUp(limit, memoryRoundingBytes)
		}
	case "exception":
		limit, ok = roundUp(*policy.MemoryLimitExceptionBytes, memoryRoundingBytes)
	case "unchanged":
		if analysis.CurrentLimits.MemoryBytes == nil {
			return 0, false, ReasonMissingCurrentMemoryLimit
		}
		limit, ok = *analysis.CurrentLimits.MemoryBytes, true
	default:
		return 0, false, ReasonInvalidSizingEvidence
	}
	if !ok {
		return 0, false, ReasonInvalidSizingEvidence
	}
	if limit < request || limit < analysis.PeakMemoryBytes {
		return 0, false, ReasonMemoryLimitBelowRequired
	}
	return limit, true, ""
}

func resourceClassFloors(resourceClass string) (cpuFloor, memoryFloor int64, valid bool) {
	switch resourceClass {
	case "lightweight":
		return 10, 32 * bytesPerMiB, true
	case "stateless":
		return 25, 64 * bytesPerMiB, true
	case "control_plane":
		return 50, 128 * bytesPerMiB, true
	case "stateful_unchanged":
		return 0, 0, true
	default:
		return 0, 0, false
	}
}

func ceilRatio(value, numerator, denominator int64) (int64, bool) {
	if value < 0 || numerator <= 0 || denominator <= 0 {
		return 0, false
	}
	quotient, remainder := value/denominator, value%denominator
	if quotient > math.MaxInt64/numerator {
		return 0, false
	}
	result := quotient * numerator
	if remainder == 0 {
		return result, true
	}
	if remainder > math.MaxInt64/numerator {
		return 0, false
	}
	remainderProduct := remainder * numerator
	increment := remainderProduct / denominator
	if remainderProduct%denominator != 0 {
		increment++
	}
	if result > math.MaxInt64-increment {
		return 0, false
	}
	return result + increment, true
}

func roundUp(value, multiple int64) (int64, bool) {
	if value < 0 || multiple <= 0 {
		return 0, false
	}
	remainder := value % multiple
	if remainder == 0 {
		return value, true
	}
	increment := multiple - remainder
	if value > math.MaxInt64-increment {
		return 0, false
	}
	return value + increment, true
}

func sizingWarnings(analysis *ContainerAnalysis) []string {
	warnings := make([]string, 0, 2)
	if analysis.RestartDelta > 0 {
		warnings = append(warnings, WarningRestartDeltaPositive)
	}
	if slices.Contains(analysis.LastReasons, "OOMKilled") {
		warnings = append(warnings, WarningLastReasonOOMKilled)
	}
	return sortedUniqueSizingValues(warnings)
}

func blockBoth(decision *Decision, reasons ...string) {
	blockCPU(&decision.CPU, reasons...)
	blockMemory(&decision.Memory, reasons...)
}

func markBothForNewCohort(decision *Decision) {
	decision.CPU.RequiresNewCohort = true
	decision.Memory.RequiresNewCohort = true
}

func blockCPU(decision *CPUDecision, reasons ...string) {
	decision.ProposedRequestMilliCPU = nil
	decision.ProposedLimitMilliCPU = nil
	decision.Action = ActionBlocked
	decision.Confidence = ConfidenceNone
	decision.BlockedReasons = sortedUniqueSizingValues(append(decision.BlockedReasons, reasons...))
}

func blockMemory(decision *MemoryDecision, reasons ...string) {
	decision.ProposedRequestBytes = nil
	decision.ProposedLimitBytes = nil
	decision.Action = ActionBlocked
	decision.Confidence = ConfidenceNone
	decision.BlockedReasons = sortedUniqueSizingValues(append(decision.BlockedReasons, reasons...))
}

func sortedUniqueSizingValues(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	result := slices.Clone(values)
	slices.Sort(result)
	return slices.Compact(result)
}

func cloneInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

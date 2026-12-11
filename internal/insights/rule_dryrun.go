package insights

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"
)

const (
	RuleDryRunEngineName    = "paprika-historical-dryrun"
	RuleDryRunEngineVersion = "1.0.0"
	MaxRuleDryRunSamples    = 10000
)

// RuleComparisonOp is the bounded comparison operator subset for first-slice dry runs.
type RuleComparisonOp string

const (
	RuleOpGT  RuleComparisonOp = ">"
	RuleOpGTE RuleComparisonOp = ">="
	RuleOpLT  RuleComparisonOp = "<"
	RuleOpLTE RuleComparisonOp = "<="
)

// RuleNoDataPolicy defines how missing, stale, invalid, or counter-reset points are handled.
type RuleNoDataPolicy string

const (
	RuleNoDataUnspecified   RuleNoDataPolicy = "unspecified"
	RuleNoDataMarkUnknown   RuleNoDataPolicy = "mark_unknown"
	RuleNoDataResetToNormal RuleNoDataPolicy = "reset_to_normal"
	RuleNoDataKeepLastState RuleNoDataPolicy = "keep_last_state"
)

// RuleEvaluationState is the deterministic alert-state outcome at an evaluation timestamp.
type RuleEvaluationState string

const (
	RuleStateWarmup  RuleEvaluationState = "warmup"
	RuleStateNormal  RuleEvaluationState = "normal"
	RuleStatePending RuleEvaluationState = "pending"
	RuleStateFiring  RuleEvaluationState = "firing"
	RuleStateUnknown RuleEvaluationState = "unknown"
)

// RuleObservationStatus distinguishes valid values from missing, stale, invalid, or counter-reset samples.
type RuleObservationStatus string

const (
	RuleObsObserved     RuleObservationStatus = "observed"
	RuleObsMissing      RuleObservationStatus = "missing"
	RuleObsStale        RuleObservationStatus = "stale"
	RuleObsInvalid      RuleObservationStatus = "invalid"
	RuleObsCounterReset RuleObservationStatus = "counter_reset"
)

// RuleDryRunObservation is a single bounded input sample for historical dry-run evaluation.
type RuleDryRunObservation struct {
	Timestamp time.Time             `json:"timestamp"`
	Value     *float64              `json:"value,omitempty"`
	Status    RuleObservationStatus `json:"status"`
}

// RuleDryRunSpec captures the complete versioned rule & boundary contract persisted with each run.
type RuleDryRunSpec struct {
	RuleRevision    string              `json:"ruleRevision"`
	QueryRevision   string              `json:"queryRevision"`
	InputIdentity   string              `json:"inputIdentity"`
	MetricLabel     string              `json:"metricLabel"`
	Unit            string              `json:"unit"`
	Operator        RuleComparisonOp    `json:"operator"`
	Threshold       float64             `json:"threshold"`
	CadenceSeconds  int                 `json:"cadenceSeconds"`
	HoldSeconds     int                 `json:"holdSeconds"`
	WarmupSeconds   int                 `json:"warmupSeconds"`
	RecoverySeconds int                 `json:"recoverySeconds"`
	InitialState    RuleEvaluationState `json:"initialState"`
	NoDataPolicy    RuleNoDataPolicy    `json:"noDataPolicy"`
}

// RuleDryRunStep is the evaluated state at one timestamp.
type RuleDryRunStep struct {
	Timestamp     time.Time             `json:"timestamp"`
	Value         *float64              `json:"value,omitempty"`
	ObsStatus     RuleObservationStatus `json:"obsStatus"`
	Predicate     *bool                 `json:"predicate,omitempty"`
	State         RuleEvaluationState   `json:"state"`
	HoldElapsedMs int64                 `json:"holdElapsedMs"`
	Reason        string                `json:"reason,omitempty"`
}

// RuleDryRunEpisode summarizes a contiguous Pending or Firing interval [Start, End).
type RuleDryRunEpisode struct {
	State           RuleEvaluationState `json:"state"`
	Start           time.Time           `json:"start"`
	EndExclusive    time.Time           `json:"endExclusive"`
	DurationSeconds int                 `json:"durationSeconds"`
	PeakValue       *float64            `json:"peakValue,omitempty"`
}

// RuleDryRunReceipt is the persisted, read-only dry-run evaluation output.
type RuleDryRunReceipt struct {
	Engine                    string              `json:"engine"`
	EngineVersion             string              `json:"engineVersion"`
	RunMode                   string              `json:"runMode"`
	ExternalEngineParityClaim bool                `json:"externalEngineParityClaim"`
	Spec                      RuleDryRunSpec      `json:"spec"`
	Steps                     []RuleDryRunStep    `json:"steps"`
	PendingEpisodes           []RuleDryRunEpisode `json:"pendingEpisodes"`
	FiringEpisodes            []RuleDryRunEpisode `json:"firingEpisodes"`
	TotalFiringEpisodes       int                 `json:"totalFiringEpisodes"`
}

// RuleRevisionDiff records changed evaluation steps between two rule revisions over unchanged inputs.
type RuleRevisionDiff struct {
	InputIdentity      string               `json:"inputIdentity"`
	BaselineRevision   string               `json:"baselineRevision"`
	CandidateRevision  string               `json:"candidateRevision"`
	ChangedSteps       []RuleRevisionChange `json:"changedSteps"`
	FiringEpisodeDelta int                  `json:"firingEpisodeDelta"`
}

// RuleRevisionChange identifies one timestamp whose evaluation changed between revisions.
type RuleRevisionChange struct {
	Timestamp      time.Time           `json:"timestamp"`
	BaselineState  RuleEvaluationState `json:"baselineState"`
	CandidateState RuleEvaluationState `json:"candidateState"`
}

func evalRulePredicate(op RuleComparisonOp, value, threshold float64) (bool, error) {
	switch op {
	case RuleOpGT:
		return value > threshold, nil
	case RuleOpGTE:
		return value >= threshold, nil
	case RuleOpLT:
		return value < threshold, nil
	case RuleOpLTE:
		return value <= threshold, nil
	default:
		return false, fmt.Errorf("unsupported comparison operator %q", op)
	}
}

type ruleEvalCursor struct {
	state         RuleEvaluationState
	pendingSince  *time.Time
	recoverySince *time.Time
}

func validateRuleDryRunInputs(spec *RuleDryRunSpec, observations []RuleDryRunObservation) error {
	if len(observations) == 0 {
		return errors.New("observations must not be empty")
	}
	if len(observations) > MaxRuleDryRunSamples {
		return fmt.Errorf("observations exceed bounded limit (%d > %d)", len(observations), MaxRuleDryRunSamples)
	}
	if spec.CadenceSeconds <= 0 {
		return errors.New("cadenceSeconds must be positive")
	}
	if spec.HoldSeconds < 0 || spec.WarmupSeconds < 0 || spec.RecoverySeconds < 0 {
		return errors.New("holdSeconds, warmupSeconds, and recoverySeconds must be non-negative")
	}
	if spec.InitialState == "" {
		spec.InitialState = RuleStateNormal
	}
	if spec.NoDataPolicy == "" {
		spec.NoDataPolicy = RuleNoDataUnspecified
	}
	return nil
}

func applyNonObservedStep(cur *ruleEvalCursor, policy RuleNoDataPolicy, ts time.Time, obs RuleDryRunObservation, status RuleObservationStatus) RuleDryRunStep {
	cur.recoverySince = nil
	reason := fmt.Sprintf("Observation status: %s", status)
	switch policy {
	case RuleNoDataResetToNormal:
		cur.pendingSince = nil
		cur.state = RuleStateNormal
	case RuleNoDataKeepLastState:
		if cur.state == RuleStatePending {
			cur.pendingSince = nil
		}
	case RuleNoDataMarkUnknown:
		cur.pendingSince = nil
		cur.state = RuleStateUnknown
	case RuleNoDataUnspecified:
		cur.pendingSince = nil
		cur.state = RuleStateUnknown
		reason = fmt.Sprintf("Missing/non-observed input (%s) with unspecified no-data policy", status)
	default:
		cur.pendingSince = nil
		cur.state = RuleStateUnknown
	}
	return RuleDryRunStep{
		Timestamp: ts,
		Value:     obs.Value,
		ObsStatus: status,
		State:     cur.state,
		Reason:    reason,
	}
}

func applyObservedPredicate(cur *ruleEvalCursor, pred bool, ts time.Time, holdDur, recoveryDur time.Duration) int64 {
	if pred {
		cur.recoverySince = nil
		if cur.pendingSince == nil {
			t := ts
			cur.pendingSince = &t
		}
		elapsed := ts.Sub(*cur.pendingSince)
		if elapsed >= holdDur {
			cur.state = RuleStateFiring
		} else {
			cur.state = RuleStatePending
		}
		return elapsed.Milliseconds()
	}
	cur.pendingSince = nil
	if cur.state != RuleStateFiring || recoveryDur <= 0 {
		cur.recoverySince = nil
		cur.state = RuleStateNormal
		return 0
	}
	if cur.recoverySince == nil {
		t := ts
		cur.recoverySince = &t
	}
	if ts.Sub(*cur.recoverySince) >= recoveryDur {
		cur.state = RuleStateNormal
		cur.recoverySince = nil
	}
	return 0
}

func isValidObservedSample(status RuleObservationStatus, val *float64) bool {
	return status == RuleObsObserved && val != nil && !math.IsNaN(*val) && !math.IsInf(*val, 0)
}

// EvaluateHistoricalRuleDryRun deterministically replays a bounded rule over retained observations.
// Simulation is strictly read-only and never enables policies or dispatches notifications.
func EvaluateHistoricalRuleDryRun(spec *RuleDryRunSpec, observations []RuleDryRunObservation) (*RuleDryRunReceipt, error) {
	if spec == nil {
		return nil, errors.New("rule dry-run spec is required")
	}
	specCopy := *spec
	if err := validateRuleDryRunInputs(&specCopy, observations); err != nil {
		return nil, err
	}

	sorted := append([]RuleDryRunObservation(nil), observations...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Timestamp.Before(sorted[j].Timestamp)
	})

	firstTS := sorted[0].Timestamp
	cadence := time.Duration(specCopy.CadenceSeconds) * time.Second
	holdDur := time.Duration(specCopy.HoldSeconds) * time.Second
	warmupDur := time.Duration(specCopy.WarmupSeconds) * time.Second
	recoveryDur := time.Duration(specCopy.RecoverySeconds) * time.Second

	cur := ruleEvalCursor{state: specCopy.InitialState}
	steps := make([]RuleDryRunStep, 0, len(sorted))
	for _, obs := range sorted {
		ts := obs.Timestamp.UTC()
		status := obs.Status
		if status == "" {
			status = RuleObsObserved
		}
		if warmupDur > 0 && ts.Sub(firstTS) < warmupDur {
			steps = append(steps, RuleDryRunStep{
				Timestamp: ts,
				Value:     obs.Value,
				ObsStatus: status,
				State:     RuleStateWarmup,
				Reason:    "Within rule warm-up window",
			})
			continue
		}
		if !isValidObservedSample(status, obs.Value) {
			steps = append(steps, applyNonObservedStep(&cur, specCopy.NoDataPolicy, ts, obs, status))
			continue
		}
		pred, err := evalRulePredicate(specCopy.Operator, *obs.Value, specCopy.Threshold)
		if err != nil {
			return nil, err
		}
		predCopy := pred
		elapsedMs := applyObservedPredicate(&cur, pred, ts, holdDur, recoveryDur)
		steps = append(steps, RuleDryRunStep{
			Timestamp:     ts,
			Value:         obs.Value,
			ObsStatus:     status,
			Predicate:     &predCopy,
			State:         cur.state,
			HoldElapsedMs: elapsedMs,
		})
	}

	pendingEpisodes := collectDryRunEpisodes(steps, RuleStatePending, cadence)
	firingEpisodes := collectDryRunEpisodes(steps, RuleStateFiring, cadence)

	return &RuleDryRunReceipt{
		Engine:                    RuleDryRunEngineName,
		EngineVersion:             RuleDryRunEngineVersion,
		RunMode:                   "simulated",
		ExternalEngineParityClaim: false,
		Spec:                      specCopy,
		Steps:                     steps,
		PendingEpisodes:           pendingEpisodes,
		FiringEpisodes:            firingEpisodes,
		TotalFiringEpisodes:       len(firingEpisodes),
	}, nil
}

func updateEpisodePeak(ep *RuleDryRunEpisode, value *float64) {
	if value == nil {
		return
	}
	if ep.PeakValue == nil || *value > *ep.PeakValue {
		v := *value
		ep.PeakValue = &v
	}
}

func collectDryRunEpisodes(steps []RuleDryRunStep, target RuleEvaluationState, cadence time.Duration) []RuleDryRunEpisode {
	episodes := make([]RuleDryRunEpisode, 0)
	var current *RuleDryRunEpisode
	for i := range steps {
		step := steps[i]
		if step.State != target {
			if current != nil {
				current.EndExclusive = step.Timestamp
				current.DurationSeconds = int(current.EndExclusive.Sub(current.Start).Seconds())
				episodes = append(episodes, *current)
				current = nil
			}
			continue
		}
		if current == nil {
			current = &RuleDryRunEpisode{State: target, Start: step.Timestamp}
		}
		updateEpisodePeak(current, step.Value)
		if i+1 < len(steps) {
			current.EndExclusive = steps[i+1].Timestamp
		} else {
			current.EndExclusive = step.Timestamp.Add(cadence)
		}
		current.DurationSeconds = int(current.EndExclusive.Sub(current.Start).Seconds())
	}
	if current != nil {
		episodes = append(episodes, *current)
	}
	return episodes
}

// CompareRuleDryRunRevisions compares two runs evaluated over the exact same retained observations.
func CompareRuleDryRunRevisions(baseline, candidate *RuleDryRunReceipt) (*RuleRevisionDiff, error) {
	if baseline == nil || candidate == nil {
		return nil, errors.New("both baseline and candidate receipts are required")
	}
	if baseline.Spec.InputIdentity != candidate.Spec.InputIdentity {
		return nil, fmt.Errorf("input identities differ (%q vs %q)", baseline.Spec.InputIdentity, candidate.Spec.InputIdentity)
	}
	if len(baseline.Steps) != len(candidate.Steps) {
		return nil, errors.New("receipts do not have matching observation series length")
	}

	changes := make([]RuleRevisionChange, 0)
	for i := range baseline.Steps {
		b := baseline.Steps[i]
		c := candidate.Steps[i]
		if !b.Timestamp.Equal(c.Timestamp) {
			return nil, fmt.Errorf("observation timestamp mismatch at index %d", i)
		}
		if b.State != c.State {
			changes = append(changes, RuleRevisionChange{
				Timestamp:      b.Timestamp,
				BaselineState:  b.State,
				CandidateState: c.State,
			})
		}
	}

	return &RuleRevisionDiff{
		InputIdentity:      baseline.Spec.InputIdentity,
		BaselineRevision:   baseline.Spec.RuleRevision,
		CandidateRevision:  candidate.Spec.RuleRevision,
		ChangedSteps:       changes,
		FiringEpisodeDelta: candidate.TotalFiringEpisodes - baseline.TotalFiringEpisodes,
	}, nil
}

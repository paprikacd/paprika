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
	Engine                     string              `json:"engine"`
	EngineVersion              string              `json:"engineVersion"`
	RunMode                    string              `json:"runMode"`
	ExternalEngineParityClaim  bool                `json:"externalEngineParityClaim"`
	Spec                       RuleDryRunSpec      `json:"spec"`
	Steps                      []RuleDryRunStep    `json:"steps"`
	PendingEpisodes            []RuleDryRunEpisode `json:"pendingEpisodes"`
	FiringEpisodes             []RuleDryRunEpisode `json:"firingEpisodes"`
	TotalFiringEpisodes        int                 `json:"totalFiringEpisodes"`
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

// EvaluateHistoricalRuleDryRun deterministically replays a bounded rule over retained observations.
// Simulation is strictly read-only and never enables policies or dispatches notifications.
func EvaluateHistoricalRuleDryRun(spec RuleDryRunSpec, observations []RuleDryRunObservation) (*RuleDryRunReceipt, error) {
	if len(observations) == 0 {
		return nil, errors.New("observations must not be empty")
	}
	if len(observations) > MaxRuleDryRunSamples {
		return nil, fmt.Errorf("observations exceed bounded limit (%d > %d)", len(observations), MaxRuleDryRunSamples)
	}
	if spec.CadenceSeconds <= 0 {
		return nil, errors.New("cadenceSeconds must be positive")
	}
	if spec.HoldSeconds < 0 || spec.WarmupSeconds < 0 || spec.RecoverySeconds < 0 {
		return nil, errors.New("holdSeconds, warmupSeconds, and recoverySeconds must be non-negative")
	}
	if spec.InitialState == "" {
		spec.InitialState = RuleStateNormal
	}
	if spec.NoDataPolicy == "" {
		spec.NoDataPolicy = RuleNoDataUnspecified
	}

	sorted := append([]RuleDryRunObservation(nil), observations...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Timestamp.Before(sorted[j].Timestamp)
	})

	firstTS := sorted[0].Timestamp
	cadence := time.Duration(spec.CadenceSeconds) * time.Second
	holdDur := time.Duration(spec.HoldSeconds) * time.Second
	warmupDur := time.Duration(spec.WarmupSeconds) * time.Second
	recoveryDur := time.Duration(spec.RecoverySeconds) * time.Second

	state := spec.InitialState
	var pendingSince *time.Time
	var recoverySince *time.Time

	steps := make([]RuleDryRunStep, 0, len(sorted))
	for _, obs := range sorted {
		ts := obs.Timestamp.UTC()
		status := obs.Status
		if status == "" {
			status = RuleObsObserved
		}

		// Warm-up gate before first eligible evaluation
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

		// Non-observed (missing, stale, invalid, counter_reset) handling
		validObserved := status == RuleObsObserved && obs.Value != nil && !math.IsNaN(*obs.Value) && !math.IsInf(*obs.Value, 0)
		if !validObserved {
			recoverySince = nil
			reason := fmt.Sprintf("Observation status: %s", status)
			switch spec.NoDataPolicy {
			case RuleNoDataResetToNormal:
				pendingSince = nil
				state = RuleStateNormal
			case RuleNoDataKeepLastState:
				// Hold timer does not advance during non-observed samples.
				if state == RuleStatePending {
					pendingSince = nil
				}
			default: // unspecified or mark_unknown
				// An unknown observation cannot imply firing at a later timestamp while no-data policy is unspecified.
				pendingSince = nil
				state = RuleStateUnknown
				if spec.NoDataPolicy == RuleNoDataUnspecified {
					reason = fmt.Sprintf("Missing/non-observed input (%s) with unspecified no-data policy", status)
				}
			}
			steps = append(steps, RuleDryRunStep{
				Timestamp: ts,
				Value:     obs.Value,
				ObsStatus: status,
				State:     state,
				Reason:    reason,
			})
			continue
		}

		pred, err := evalRulePredicate(spec.Operator, *obs.Value, spec.Threshold)
		if err != nil {
			return nil, err
		}
		predCopy := pred

		var elapsedMs int64
		if pred {
			recoverySince = nil
			if pendingSince == nil {
				t := ts
				pendingSince = &t
			}
			elapsed := ts.Sub(*pendingSince)
			elapsedMs = elapsed.Milliseconds()
			if elapsed >= holdDur {
				state = RuleStateFiring
			} else {
				state = RuleStatePending
			}
		} else {
			pendingSince = nil
			if state == RuleStateFiring && recoveryDur > 0 {
				if recoverySince == nil {
					t := ts
					recoverySince = &t
				}
				if ts.Sub(*recoverySince) >= recoveryDur {
					state = RuleStateNormal
					recoverySince = nil
				}
			} else {
				recoverySince = nil
				state = RuleStateNormal
			}
		}

		steps = append(steps, RuleDryRunStep{
			Timestamp:     ts,
			Value:         obs.Value,
			ObsStatus:     status,
			Predicate:     &predCopy,
			State:         state,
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
		Spec:                      spec,
		Steps:                     steps,
		PendingEpisodes:           pendingEpisodes,
		FiringEpisodes:            firingEpisodes,
		TotalFiringEpisodes:       len(firingEpisodes),
	}, nil
}

func collectDryRunEpisodes(steps []RuleDryRunStep, target RuleEvaluationState, cadence time.Duration) []RuleDryRunEpisode {
	episodes := make([]RuleDryRunEpisode, 0)
	var current *RuleDryRunEpisode
	for i, step := range steps {
		if step.State == target {
			if current == nil {
				ep := RuleDryRunEpisode{
					State: target,
					Start: step.Timestamp,
				}
				if step.Value != nil {
					v := *step.Value
					ep.PeakValue = &v
				}
				current = &ep
			} else if step.Value != nil && (current.PeakValue == nil || *step.Value > *current.PeakValue) {
				v := *step.Value
				current.PeakValue = &v
			}
			// EndExclusive is the next step's timestamp if present, else timestamp + cadence.
			if i+1 < len(steps) {
				current.EndExclusive = steps[i+1].Timestamp
			} else {
				current.EndExclusive = step.Timestamp.Add(cadence)
			}
			current.DurationSeconds = int(current.EndExclusive.Sub(current.Start).Seconds())
		} else if current != nil {
			current.EndExclusive = step.Timestamp
			current.DurationSeconds = int(current.EndExclusive.Sub(current.Start).Seconds())
			episodes = append(episodes, *current)
			current = nil
		}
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

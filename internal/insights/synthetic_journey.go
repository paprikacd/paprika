package insights

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// JourneyRunOutcome classifies one recorded or scheduled synthetic browser run.
type JourneyRunOutcome string

const (
	JourneyOutcomePassed  JourneyRunOutcome = "passed"
	JourneyOutcomeFailed  JourneyRunOutcome = "failed"
	JourneyOutcomeMissing JourneyRunOutcome = "missing"
)

// JourneyStepStatus distinguishes executed pass/fail steps from steps never executed.
type JourneyStepStatus string

const (
	JourneyStepPassed JourneyStepStatus = "passed"
	JourneyStepFailed JourneyStepStatus = "failed"
	JourneyStepNotRun JourneyStepStatus = "not_run"
)

// JourneyArtifactRef is a sanitized, authorized retained evidence reference (screenshot, HAR summary, error JSON).
type JourneyArtifactRef struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	LocationURI string `json:"locationUri"`
	Sanitized   bool   `json:"sanitized"`
	Authorized  bool   `json:"authorized"`
	Summary     string `json:"summary,omitempty"`
}

// JourneyTraceLink links a recorded journey run to a trace ONLY when correlation was explicitly verified.
type JourneyTraceLink struct {
	TraceID             string `json:"traceId"`
	ProviderID          string `json:"providerId"`
	CorrelationVerified bool   `json:"correlationVerified"`
}

// JourneyStepRecord is one ordered step (with optional nested sub-steps) in a recorded run.
type JourneyStepRecord struct {
	Order        int                 `json:"order"`
	Name         string              `json:"name"`
	Status       JourneyStepStatus   `json:"status"`
	OffsetMs     *int64              `json:"offsetMs,omitempty"`
	DurationMs   *int64              `json:"durationMs,omitempty"` // nil for not_run; never coerced to 0
	Assertion    string              `json:"assertion,omitempty"`
	ErrorCode    string              `json:"errorCode,omitempty"`
	ErrorMessage string              `json:"errorMessage,omitempty"`
	SubSteps     []JourneyStepRecord `json:"subSteps,omitempty"`
}

// RecordedJourneyRun is one imported/external recorded synthetic browser journey execution.
type RecordedJourneyRun struct {
	RunID             string               `json:"runId"`
	TrafficClass      string               `json:"trafficClass"` // always "test_traffic"
	JourneyID         string               `json:"journeyId"`
	JourneyVersion    string               `json:"journeyVersion"`
	RunnerVersion     string               `json:"runnerVersion"`
	BrowserVersion    string               `json:"browserVersion"`
	AssertionRevision string               `json:"assertionRevision"`
	Location          string               `json:"location"`
	ScheduleID        string               `json:"scheduleId,omitempty"`
	StartTime         time.Time            `json:"startTime"`
	EndTime           time.Time            `json:"endTime"`
	Outcome           JourneyRunOutcome    `json:"outcome"`
	ElapsedMs         int64                `json:"elapsedMs"`
	Steps             []JourneyStepRecord  `json:"steps"`
	Artifacts         []JourneyArtifactRef `json:"artifacts,omitempty"`
	TraceLink         *JourneyTraceLink    `json:"traceLink,omitempty"`
}

// JourneyScheduleManifest defines the expected run count per location so missing runs can be established.
type JourneyScheduleManifest struct {
	ScheduleID         string         `json:"scheduleId"`
	ExpectedByLocation map[string]int `json:"expectedByLocation"`
	TotalExpectedRuns  int            `json:"totalExpectedRuns"`
}

// JourneyLocationSummary aggregates outcomes for one synthetic runner location.
type JourneyLocationSummary struct {
	Location  string `json:"location"`
	Scheduled *int   `json:"scheduled,omitempty"`
	Executed  int    `json:"executed"`
	Passed    int    `json:"passed"`
	Failed    int    `json:"failed"`
	Missing   *int   `json:"missing,omitempty"`
}

// JourneyLedgerSummary is the validated read-only ledger over recorded synthetic runs.
type JourneyLedgerSummary struct {
	TrafficClass          string                   `json:"trafficClass"`
	ScheduleCoverageKnown bool                     `json:"scheduleCoverageKnown"`
	ScheduledRuns         *int                     `json:"scheduledRuns,omitempty"`
	ExecutedRuns          int                      `json:"executedRuns"`
	PassedRuns            int                      `json:"passedRuns"`
	FailedRuns            int                      `json:"failedRuns"`
	MissingRuns           *int                     `json:"missingRuns,omitempty"`
	Locations             []JourneyLocationSummary `json:"locations"`
}

var sensitiveQueryParams = []string{"token", "key", "secret", "password", "auth", "signature", "cookie"}

// SanitizeJourneyArtifactRef strips credential query params and enforces explicit authorization/sanitization.
func SanitizeJourneyArtifactRef(ref JourneyArtifactRef) (JourneyArtifactRef, error) {
	if !ref.Sanitized {
		return JourneyArtifactRef{}, errors.New("unsanitized synthetic artifact references cannot be exposed")
	}
	if !ref.Authorized {
		return JourneyArtifactRef{}, errors.New("unauthorized synthetic artifact references cannot be exposed")
	}
	u, err := url.Parse(strings.TrimSpace(ref.LocationURI))
	if err != nil {
		return JourneyArtifactRef{}, fmt.Errorf("invalid artifact URI: %w", err)
	}
	u.User = nil
	q := u.Query()
	for param := range q {
		lower := strings.ToLower(param)
		for _, banned := range sensitiveQueryParams {
			if strings.Contains(lower, banned) {
				q.Del(param)
				break
			}
		}
	}
	u.RawQuery = q.Encode()
	ref.LocationURI = u.String()
	return ref, nil
}

func validateJourneyStep(i int, step *JourneyStepRecord) (int64, error) {
	if step.Status == JourneyStepNotRun {
		if step.DurationMs != nil {
			return 0, fmt.Errorf("step %q is not_run and must not carry a duration", step.Name)
		}
		return 0, nil
	}
	if step.DurationMs == nil || *step.DurationMs < 0 {
		return 0, fmt.Errorf("executed step %q (index %d) requires a non-negative duration", step.Name, i)
	}
	var subSum int64
	for j := range step.SubSteps {
		sub := &step.SubSteps[j]
		if sub.Status != JourneyStepNotRun && sub.DurationMs != nil {
			subSum += *sub.DurationMs
		}
	}
	if subSum > *step.DurationMs {
		return 0, fmt.Errorf("nested sub-steps (%d ms) exceed parent step %q (%d ms)", subSum, step.Name, *step.DurationMs)
	}
	return *step.DurationMs, nil
}

func validateJourneyHeader(run *RecordedJourneyRun) error {
	if strings.TrimSpace(run.RunID) == "" {
		return errors.New("runId is required")
	}
	if strings.TrimSpace(run.JourneyVersion) == "" || strings.TrimSpace(run.RunnerVersion) == "" || strings.TrimSpace(run.BrowserVersion) == "" {
		return errors.New("journeyVersion, runnerVersion, and browserVersion are required")
	}
	return nil
}

// ValidateRecordedJourneyRun reconciles step durations, enforces not-run vs 0ms distinction,
// sanitizes artifacts, strips unverified trace correlation, and stamps test_traffic.
func ValidateRecordedJourneyRun(run *RecordedJourneyRun) (*RecordedJourneyRun, error) {
	if run == nil {
		return nil, errors.New("journey run is required")
	}
	copyRun := *run
	if err := validateJourneyHeader(&copyRun); err != nil {
		return nil, err
	}

	copyRun.TrafficClass = "test_traffic"
	var stepSum int64
	for i := range copyRun.Steps {
		dur, err := validateJourneyStep(i, &copyRun.Steps[i])
		if err != nil {
			return nil, err
		}
		stepSum += dur
	}
	if copyRun.ElapsedMs != stepSum {
		return nil, fmt.Errorf("run %q elapsedMs (%d) does not reconcile with executed step total (%d)", copyRun.RunID, copyRun.ElapsedMs, stepSum)
	}

	sanitizedArtifacts, err := sanitizeJourneyArtifacts(copyRun.Artifacts)
	if err != nil {
		return nil, err
	}
	copyRun.Artifacts = sanitizedArtifacts
	if copyRun.TraceLink != nil && !copyRun.TraceLink.CorrelationVerified {
		copyRun.TraceLink = nil
	}
	return &copyRun, nil
}

func sanitizeJourneyArtifacts(artifacts []JourneyArtifactRef) ([]JourneyArtifactRef, error) {
	out := make([]JourneyArtifactRef, 0, len(artifacts))
	for _, a := range artifacts {
		clean, err := SanitizeJourneyArtifactRef(a)
		if err != nil {
			return nil, err
		}
		out = append(out, clean)
	}
	return out, nil
}

func finalizeLocationSummaries(order []string, byLoc map[string]*JourneyLocationSummary, manifest *JourneyScheduleManifest, summary *JourneyLedgerSummary) {
	var totalScheduled, totalMissing int
	for _, loc := range order {
		entry := byLoc[loc]
		if manifest != nil {
			sched := manifest.ExpectedByLocation[loc]
			miss := max(sched-entry.Executed, 0)
			entry.Scheduled = &sched
			entry.Missing = &miss
			totalScheduled += sched
			totalMissing += miss
		}
		summary.Locations = append(summary.Locations, *entry)
	}
	if manifest != nil {
		summary.ScheduledRuns = &totalScheduled
		summary.MissingRuns = &totalMissing
	}
}

// SummarizeJourneyRuns computes location and total run outcomes; missing counts are emitted ONLY
// when an explicit schedule manifest is provided.
func SummarizeJourneyRuns(runs []RecordedJourneyRun, manifest *JourneyScheduleManifest, locationOrder []string) JourneyLedgerSummary {
	byLoc := make(map[string]*JourneyLocationSummary)
	order := make([]string, 0, len(locationOrder))
	seen := make(map[string]bool)
	touch := func(loc string) *JourneyLocationSummary {
		if !seen[loc] {
			seen[loc] = true
			order = append(order, loc)
			byLoc[loc] = &JourneyLocationSummary{Location: loc}
		}
		return byLoc[loc]
	}

	for _, loc := range locationOrder {
		touch(loc)
	}
	if manifest != nil {
		for loc := range manifest.ExpectedByLocation {
			touch(loc)
		}
	}

	var executed, passed, failed int
	for i := range runs {
		r := &runs[i]
		switch r.Outcome {
		case JourneyOutcomeMissing:
			continue
		case JourneyOutcomePassed:
			entry := touch(r.Location)
			entry.Executed++
			entry.Passed++
			executed++
			passed++
		case JourneyOutcomeFailed:
			entry := touch(r.Location)
			entry.Executed++
			entry.Failed++
			executed++
			failed++
		}
	}

	summary := JourneyLedgerSummary{
		TrafficClass:          "test_traffic",
		ScheduleCoverageKnown: manifest != nil,
		ExecutedRuns:          executed,
		PassedRuns:            passed,
		FailedRuns:            failed,
		Locations:             make([]JourneyLocationSummary, 0, len(order)),
	}
	finalizeLocationSummaries(order, byLoc, manifest, &summary)
	return summary
}

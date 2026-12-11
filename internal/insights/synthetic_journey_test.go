package insights

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func i64(v int64) *int64 { return &v }

func TestValidateAndSummarizeRecordedJourneyRuns_F13Fixture(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 11, 11, 9, 45, 0, 0, time.UTC)

	healthyRun, err := ValidateRecordedJourneyRun(&RecordedJourneyRun{
		RunID:             "frk-001",
		JourneyID:         "checkout-journey",
		JourneyVersion:    "v3.2",
		RunnerVersion:     "k6-browser-0.54",
		BrowserVersion:    "chromium-131",
		AssertionRevision: "assert-v4",
		Location:          "Frankfurt",
		StartTime:         start,
		EndTime:           start.Add(1700 * time.Millisecond),
		Outcome:           JourneyOutcomePassed,
		ElapsedMs:         1700,
		Steps: []JourneyStepRecord{
			{Order: 1, Name: "Search", Status: JourneyStepPassed, DurationMs: i64(180)},
			{Order: 2, Name: "Select", Status: JourneyStepPassed, DurationMs: i64(240)},
			{Order: 3, Name: "Review", Status: JourneyStepPassed, DurationMs: i64(310)},
			{Order: 4, Name: "Payment", Status: JourneyStepPassed, DurationMs: i64(780)},
			{Order: 5, Name: "Confirmation", Status: JourneyStepPassed, DurationMs: i64(190)},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "test_traffic", healthyRun.TrafficClass)

	failedRun, err := ValidateRecordedJourneyRun(&RecordedJourneyRun{
		RunID:             "frk-002",
		JourneyID:         "checkout-journey",
		JourneyVersion:    "v3.2",
		RunnerVersion:     "k6-browser-0.54",
		BrowserVersion:    "chromium-131",
		AssertionRevision: "assert-v4",
		Location:          "Frankfurt",
		StartTime:         start,
		EndTime:           start.Add(2230 * time.Millisecond),
		Outcome:           JourneyOutcomeFailed,
		ElapsedMs:         2230,
		Steps: []JourneyStepRecord{
			{Order: 1, Name: "Search", Status: JourneyStepPassed, DurationMs: i64(180)},
			{Order: 2, Name: "Select", Status: JourneyStepPassed, DurationMs: i64(240)},
			{Order: 3, Name: "Review", Status: JourneyStepPassed, DurationMs: i64(310)},
			{Order: 4, Name: "Payment", Status: JourneyStepFailed, DurationMs: i64(1500), ErrorCode: "TIMEOUT"},
			{Order: 5, Name: "Confirmation", Status: JourneyStepNotRun, DurationMs: nil},
		},
		Artifacts: []JourneyArtifactRef{
			{
				ID:          "art-1",
				Kind:        "error-json",
				LocationURI: "https://artifacts.internal/run/frk-002?token=secret&step=payment",
				Sanitized:   true,
				Authorized:  true,
			},
		},
		TraceLink: &JourneyTraceLink{
			TraceID:             "guessed-trace",
			ProviderID:          "tempo",
			CorrelationVerified: false,
		},
	})
	require.NoError(t, err)
	require.Nil(t, failedRun.TraceLink, "unverified trace correlation must be stripped")
	require.NotContains(t, failedRun.Artifacts[0].LocationURI, "secret")
	require.Contains(t, failedRun.Artifacts[0].LocationURI, "step=payment")

	// Not-run step with 0ms duration must fail validation (distinct from 0ms pass)
	_, err = ValidateRecordedJourneyRun(&RecordedJourneyRun{
		RunID:          "bad-not-run",
		JourneyVersion: "v3.2",
		RunnerVersion:  "k6",
		BrowserVersion: "chromium",
		ElapsedMs:      0,
		Steps:          []JourneyStepRecord{{Order: 1, Name: "Confirmation", Status: JourneyStepNotRun, DurationMs: i64(0)}},
	})
	require.Error(t, err)

	// Build 59 executed runs across Melbourne (20 pass), Frankfurt (18 pass / 2 fail), Singapore (19 pass)
	var runs []RecordedJourneyRun
	for i := 0; i < 20; i++ {
		runs = append(runs, RecordedJourneyRun{RunID: "mel", Location: "Melbourne", Outcome: JourneyOutcomePassed})
	}
	for i := 0; i < 18; i++ {
		runs = append(runs, RecordedJourneyRun{RunID: "frk-p", Location: "Frankfurt", Outcome: JourneyOutcomePassed})
	}
	for i := 0; i < 2; i++ {
		runs = append(runs, RecordedJourneyRun{RunID: "frk-f", Location: "Frankfurt", Outcome: JourneyOutcomeFailed})
	}
	for i := 0; i < 19; i++ {
		runs = append(runs, RecordedJourneyRun{RunID: "sgp", Location: "Singapore", Outcome: JourneyOutcomePassed})
	}

	// Without schedule manifest -> coverage unknown, missing is nil
	noManifest := SummarizeJourneyRuns(runs, nil, []string{"Melbourne", "Frankfurt", "Singapore"})
	require.False(t, noManifest.ScheduleCoverageKnown)
	require.Nil(t, noManifest.MissingRuns)
	require.Equal(t, 59, noManifest.ExecutedRuns)

	// With 60-run schedule manifest -> 57 passed, 2 failed, 1 missing, 59 executed
	manifest := &JourneyScheduleManifest{
		ScheduleID: "sched-checkout-1m",
		ExpectedByLocation: map[string]int{
			"Melbourne": 20,
			"Frankfurt": 20,
			"Singapore": 20,
		},
		TotalExpectedRuns: 60,
	}
	withManifest := SummarizeJourneyRuns(runs, manifest, []string{"Melbourne", "Frankfurt", "Singapore"})
	require.True(t, withManifest.ScheduleCoverageKnown)
	require.NotNil(t, withManifest.ScheduledRuns)
	require.Equal(t, 60, *withManifest.ScheduledRuns)
	require.Equal(t, 59, withManifest.ExecutedRuns)
	require.Equal(t, 57, withManifest.PassedRuns)
	require.Equal(t, 2, withManifest.FailedRuns)
	require.Equal(t, 1, *withManifest.MissingRuns)
}

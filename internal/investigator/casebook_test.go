package investigator

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBuildCasebookRecord_CanonicalF09FixtureAndImmutability(t *testing.T) {
	t.Parallel()

	winStart := time.Date(2026, 11, 11, 9, 41, 0, 0, time.UTC)
	winEnd := time.Date(2026, 11, 11, 9, 53, 0, 0, time.UTC)
	selectedTime := time.Date(2026, 11, 11, 9, 52, 0, 0, time.UTC)

	rec, err := BuildCasebookRecord(&CasebookBuildInput{
		Namespace:          "production",
		Application:        "checkout",
		Project:            "payments",
		Title:              "Checkout release investigation",
		Narrative:          "Saved evidence for the Checkout release to support follow-up analysis. Logs were not captured because the source was unavailable at capture time.",
		Actor:              "oncall@acme.io",
		CapturedAt:         winEnd,
		WindowStart:        winStart,
		WindowEndExclusive: winEnd,
		Manifest: CasebookSignalManifest{
			MetricObservations: 72,
			MetricTimestamps:   12,
			MetricSeries:       3,
			MetricCohorts:      2,
			MetricsState:       CasebookSignalCaptured,
			TraceCount:         5,
			TracesState:        CasebookSignalCaptured,
			LogCount:           0,
			LogsState:          CasebookSignalNotCaptured,
			LogsReason:         "Source unavailable",
		},
		Items: []CasebookEvidenceItem{
			{
				EvidenceID:          "ev-latency",
				Kind:                CasebookEvidenceMetric,
				SourceQueryIdentity: "metrics.checkout.latency",
				Provider:            "prometheus",
				WindowStart:         winStart,
				WindowEndExclusive:  winEnd,
				CapturedAt:          winEnd,
				SelectedTime:        selectedTime,
				Units:               "ms",
				Revision:            "f7b4d6a",
				Summary:             "Checkout p95 latency elevated in candidate cohort",
				ObservationCount:    36,
				TimestampCount:      12,
				SeriesCount:         3,
				CohortCount:         2,
			},
			{
				EvidenceID:          "ev-errors",
				Kind:                CasebookEvidenceMetric,
				SourceQueryIdentity: "metrics.checkout.errors",
				Provider:            "prometheus",
				WindowStart:         winStart,
				WindowEndExclusive:  winEnd,
				CapturedAt:          winEnd,
				Units:               "count",
				Revision:            "a2e91d8",
				Summary:             "Checkout 5xx error count",
				ObservationCount:    36,
			},
			{
				EvidenceID:          "ev-traces",
				Kind:                CasebookEvidenceTrace,
				SourceQueryIdentity: "traces.checkout.flow",
				Provider:            "tempo",
				WindowStart:         winStart,
				WindowEndExclusive:  winEnd,
				CapturedAt:          winEnd,
				Units:               "—",
				Revision:            "d4c9e7b",
				Summary:             "5 slow checkout spans captured",
				ObservationCount:    5,
			},
		},
		Notes: []CasebookNote{
			{Kind: CasebookNoteObservation, Body: "Checkout behavior deviates in the captured window relative to expected patterns."},
			{Kind: CasebookNoteCandidateExplanation, Body: "Release changes in the checkout path may be contributing to the observed behavior."},
			{Kind: CasebookNoteNextAction, Body: "Review the captured metrics and traces, then open a separate current observation for comparison."},
		},
		SchematicNodes: []string{"checkout", "checkout-api", "checkout-worker"},
	})
	require.NoError(t, err)

	// Canonical F09 assertions: Saved partial snapshot with 72 metric observations, 5 traces, logs not captured.
	require.Equal(t, CasebookSchemaVersion, rec.SchemaVersion)
	require.Equal(t, CasebookCapturePartial, rec.Capture.CaptureState)
	require.Equal(t, "Saved partial snapshot", rec.Capture.StatusLabel)
	require.Equal(t, int32(72), rec.Capture.Manifest.MetricObservations)
	require.Equal(t, int32(12), rec.Capture.Manifest.MetricTimestamps)
	require.Equal(t, int32(3), rec.Capture.Manifest.MetricSeries)
	require.Equal(t, int32(2), rec.Capture.Manifest.MetricCohorts)
	require.Equal(t, int32(5), rec.Capture.Manifest.TraceCount)
	require.Equal(t, CasebookSignalNotCaptured, rec.Capture.Manifest.LogsState)
	require.Equal(t, "Source unavailable", rec.Capture.Manifest.LogsReason)
	require.Len(t, rec.Notes, 3)
	require.Equal(t, "ev-latency", rec.SelectedEvidenceID)

	// Updating editable notes preserves the immutable capture digest and items verbatim.
	updated, err := ApplyCasebookNotesUpdate(rec, &CasebookNotesUpdate{
		Title:              rec.Title,
		Narrative:          rec.Narrative + " Follow-up confirmed.",
		SelectedEvidenceID: "ev-traces",
		Notes: append(rec.Notes, CasebookNote{
			Kind: CasebookNoteNextAction,
			Body: "Compare against live metrics after rollback check.",
		}),
		Actor: "reviewer@acme.io",
		Now:   winEnd.Add(5 * time.Minute),
	})
	require.NoError(t, err)
	require.Equal(t, uint32(2), updated.Revision)
	require.Equal(t, "ev-traces", updated.SelectedEvidenceID)
	require.Len(t, updated.Notes, 4)
	require.NoError(t, VerifyCaptureImmutability(rec, updated))

	// Mutating capture digest fails immutability check.
	tampered := cloneCasebookRecord(updated)
	tampered.Capture.ContentDigest = "tampered"
	require.ErrorIs(t, VerifyCaptureImmutability(rec, tampered), ErrCasebookImmutableCapture)
}

func TestCasebook_LimitsRedactionAndIncompatibleSchemaFallback(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)

	// Exceeding observation cap marks capture truncated and redacts bearer tokens.
	pts := make([]CasebookObservationPoint, CasebookMaxObservationsPerItem+20)
	for i := range pts {
		pts[i] = CasebookObservationPoint{OccurredAt: now.Add(-time.Duration(i) * time.Second), Value: float64(i), HasValue: true}
	}
	rec, err := BuildCasebookRecord(&CasebookBuildInput{
		Namespace:   "production",
		Application: "checkout",
		Title:       "Token check",
		CapturedAt:  now,
		Items: []CasebookEvidenceItem{
			{
				Kind:                CasebookEvidenceMetric,
				SourceQueryIdentity: "metrics.checkout.latency",
				Summary:             "Authorization: Bearer supersecret123456",
				Points:              pts,
			},
		},
	})
	require.NoError(t, err)
	require.True(t, rec.Capture.Truncated)
	require.Len(t, rec.Capture.Items[0].Points, CasebookMaxObservationsPerItem)
	require.NotContains(t, rec.Capture.Items[0].Summary, "supersecret123456")
	require.Contains(t, rec.Capture.Items[0].Summary, "[REDACTED]")
	require.NotEmpty(t, rec.Capture.RedactionNotice)

	// Future incompatible schema falls back safely to read-only instead of failing.
	futureJSON, err := json.Marshal(map[string]any{
		"schemaVersion": 99,
		"namespace":     "production",
		"application":   "checkout",
		"project":       "payments",
		"caseId":        "case-future",
		"title":         "Future capture",
		"revision":      4,
	})
	require.NoError(t, err)
	decoded, err := DecodeCasebookRecord(futureJSON)
	require.NoError(t, err)
	require.True(t, decoded.SchemaIncompatible)
	require.Equal(t, CasebookCaptureIncompatible, decoded.Capture.CaptureState)
	require.Contains(t, decoded.SchemaNotice, "version 99")

	// Rejects editing an incompatible schema record.
	_, err = ApplyCasebookNotesUpdate(decoded, &CasebookNotesUpdate{
		Title: "Overwrite attempt",
		Notes: []CasebookNote{{Kind: CasebookNoteObservation, Body: "Test"}},
	})
	require.ErrorIs(t, err, ErrCasebookImmutableCapture)
}

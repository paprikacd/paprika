package apiserver

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/clock"
)

func TestInvestigationCasebookRPCs_CreateReopenNotesConflictAndCompare(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))

	winStart := time.Date(2026, 11, 11, 9, 41, 0, 0, time.UTC)
	winEnd := time.Date(2026, 11, 11, 9, 53, 0, 0, time.UTC)
	selectedTime := time.Date(2026, 11, 11, 9, 52, 0, 0, time.UTC)

	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "production"},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "payments",
			Stages:  []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "prod", Ring: 1}},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			SourceRevision: "f7b4d6a",
		},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app).Build()
	clk := clock.NewFake(winEnd)
	srv := NewPaprikaServer(c, nil, WithClock(clk))

	// 1. Create canonical F09 partial snapshot (72 metric observations, 5 traces, unavailable logs).
	created, err := srv.CreateInvestigationCasebook(context.Background(), connect.NewRequest(&paprikav1.CreateInvestigationCasebookRequest{
		Namespace:                "production",
		Application:              "checkout",
		Project:                  "payments",
		Title:                    "Checkout release investigation",
		Narrative:                "Saved evidence for the Checkout release.",
		WindowStartUnixMs:        winStart.UnixMilli(),
		WindowEndExclusiveUnixMs: winEnd.UnixMilli(),
		Manifest: &paprikav1.CasebookSignalManifest{
			MetricObservations: 72,
			MetricTimestamps:   12,
			MetricSeries:       3,
			MetricCohorts:      2,
			MetricsState:       paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_CAPTURED,
			TraceCount:         5,
			TracesState:        paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_CAPTURED,
			LogCount:           0,
			LogsState:          paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_NOT_CAPTURED,
			LogsReason:         "Source unavailable",
		},
		Items: []*paprikav1.CasebookEvidenceItem{
			{
				EvidenceId:               "ev-latency",
				Kind:                     paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_METRIC_OBSERVATION,
				SourceQueryIdentity:      "metrics.checkout.latency",
				WindowStartUnixMs:        winStart.UnixMilli(),
				WindowEndExclusiveUnixMs: winEnd.UnixMilli(),
				CapturedAtUnixMs:         winEnd.UnixMilli(),
				SelectedTimeUnixMs:       selectedTime.UnixMilli(),
				Units:                    "ms",
				Revision:                 "f7b4d6a",
				Summary:                  "Checkout latency p95 elevated",
				ObservationCount:         36,
			},
			{
				EvidenceId:               "ev-traces",
				Kind:                     paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_TRACE,
				SourceQueryIdentity:      "traces.checkout.flow",
				WindowStartUnixMs:        winStart.UnixMilli(),
				WindowEndExclusiveUnixMs: winEnd.UnixMilli(),
				CapturedAtUnixMs:         winEnd.UnixMilli(),
				Units:                    "—",
				Revision:                 "d4c9e7b",
				Summary:                  "5 slow checkout spans",
				ObservationCount:         5,
			},
		},
		Notes: []*paprikav1.CasebookNote{
			{Kind: paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_OBSERVATION, Body: "Checkout behavior deviates in the captured window."},
			{Kind: paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_CANDIDATE_EXPLANATION, Body: "Release changes may be contributing."},
			{Kind: paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_NEXT_ACTION, Body: "Open a separate current observation for comparison."},
		},
		SchematicNodes: []string{"checkout", "checkout-api", "checkout-worker"},
	}))
	require.NoError(t, err)
	cb := created.Msg.GetCasebook()
	require.Equal(t, paprikav1.CasebookCaptureState_CASEBOOK_CAPTURE_STATE_PARTIAL, cb.GetCapture().GetCaptureState())
	require.Equal(t, "Saved partial snapshot", cb.GetCapture().GetStatusLabel())
	require.Equal(t, int32(72), cb.GetCapture().GetManifest().GetMetricObservations())
	require.Equal(t, int32(5), cb.GetCapture().GetManifest().GetTraceCount())
	require.Equal(t, paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_NOT_CAPTURED, cb.GetCapture().GetManifest().GetLogsState())
	origDigest := cb.GetCapture().GetContentDigest()

	// 2. List & Reopen preserve exact capture and gaps.
	listed, err := srv.ListInvestigationCasebooks(context.Background(), connect.NewRequest(&paprikav1.ListInvestigationCasebooksRequest{
		Namespace:   "production",
		Application: "checkout",
		Project:     "payments",
	}))
	require.NoError(t, err)
	require.Len(t, listed.Msg.GetCasebooks(), 1)

	reopened, err := srv.GetInvestigationCasebook(context.Background(), connect.NewRequest(&paprikav1.GetInvestigationCasebookRequest{
		Namespace:   "production",
		Application: "checkout",
		CaseId:      cb.GetCaseId(),
	}))
	require.NoError(t, err)
	require.Equal(t, origDigest, reopened.Msg.GetCasebook().GetCapture().GetContentDigest())
	require.Equal(t, "Source unavailable", reopened.Msg.GetCasebook().GetCapture().GetManifest().GetLogsReason())

	// 3. Stale expected_revision is rejected (conflict recovery).
	_, err = srv.SaveInvestigationCasebookNotes(context.Background(), connect.NewRequest(&paprikav1.SaveInvestigationCasebookNotesRequest{
		Namespace:        "production",
		Application:      "checkout",
		CaseId:           cb.GetCaseId(),
		Title:            cb.GetTitle(),
		Narrative:        "Conflicting edit",
		ExpectedRevision: 99,
	}))
	require.Error(t, err)
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	// 4. Valid note save updates notes and bumps revision without altering immutable capture.
	saved, err := srv.SaveInvestigationCasebookNotes(context.Background(), connect.NewRequest(&paprikav1.SaveInvestigationCasebookNotesRequest{
		Namespace:          "production",
		Application:        "checkout",
		CaseId:             cb.GetCaseId(),
		Title:              cb.GetTitle(),
		Narrative:          "Updated narrative.",
		SelectedEvidenceId: "ev-traces",
		Notes: []*paprikav1.CasebookNote{
			{Kind: paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_OBSERVATION, Body: "Updated observation."},
		},
		ExpectedRevision: 1,
	}))
	require.NoError(t, err)
	require.Equal(t, uint32(2), saved.Msg.GetCasebook().GetRevision())
	require.Equal(t, origDigest, saved.Msg.GetCasebook().GetCapture().GetContentDigest())
	require.Equal(t, "ev-traces", saved.Msg.GetCasebook().GetSelectedEvidenceId())

	// 5. Compare with current returns a separate live observation and NEVER mutates saved capture.
	clk.Add(15 * time.Minute)
	cmp, err := srv.CompareCasebookWithCurrent(context.Background(), connect.NewRequest(&paprikav1.CompareCasebookWithCurrentRequest{
		Namespace:   "production",
		Application: "checkout",
		CaseId:      cb.GetCaseId(),
	}))
	require.NoError(t, err)
	require.True(t, cmp.Msg.GetSavedCaptureUnchanged())
	require.Equal(t, "f7b4d6a", cmp.Msg.GetLiveRevision())
	require.Contains(t, cmp.Msg.GetComparisonNotice(), "does not overwrite")

	afterCmp, err := srv.GetInvestigationCasebook(context.Background(), connect.NewRequest(&paprikav1.GetInvestigationCasebookRequest{
		Namespace:   "production",
		Application: "checkout",
		CaseId:      cb.GetCaseId(),
	}))
	require.NoError(t, err)
	require.Equal(t, origDigest, afterCmp.Msg.GetCasebook().GetCapture().GetContentDigest())
	require.Equal(t, uint32(2), afterCmp.Msg.GetCasebook().GetRevision())

	// 6. Future incompatible schema ConfigMap reopens safely in read-only fallback mode.
	futureBytes, err := json.Marshal(map[string]any{
		"schemaVersion": 7,
		"namespace":     "production",
		"application":   "checkout",
		"project":       "payments",
		"caseId":        "case-future",
		"title":         "Future casebook",
		"revision":      3,
	})
	require.NoError(t, err)
	require.NoError(t, c.Create(context.Background(), &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      casebookConfigMapName("checkout", "case-future"),
			Namespace: "production",
			Labels: map[string]string{
				casebookKindLabel:    casebookKindValue,
				casebookAppLabel:     "checkout",
				casebookProjectLabel: "payments",
			},
		},
		Data: map[string]string{casebookPayloadKey: string(futureBytes)},
	}))
	futureResp, err := srv.GetInvestigationCasebook(context.Background(), connect.NewRequest(&paprikav1.GetInvestigationCasebookRequest{
		Namespace:   "production",
		Application: "checkout",
		CaseId:      "case-future",
	}))
	require.NoError(t, err)
	require.True(t, futureResp.Msg.GetCasebook().GetSchemaIncompatible())
	require.Equal(t, paprikav1.CasebookCaptureState_CASEBOOK_CAPTURE_STATE_INCOMPATIBLE, futureResp.Msg.GetCasebook().GetCapture().GetCaptureState())
}

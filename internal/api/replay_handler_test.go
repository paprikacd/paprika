package apiserver

import (
	"context"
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

func TestGetIncidentReplay_KnownThenVsEventHistoryAndMissingCapture(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))

	winStart := time.Date(2026, 11, 11, 9, 41, 0, 0, time.UTC)
	winEnd := time.Date(2026, 11, 11, 9, 53, 0, 0, time.UTC)
	occurred := time.Date(2026, 11, 11, 9, 44, 0, 0, time.UTC)
	collectorObs := time.Date(2026, 11, 11, 9, 44, 1, 0, time.UTC)
	paprikaRecv := time.Date(2026, 11, 11, 9, 46, 0, 0, time.UTC)

	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout-api", Namespace: "production"},
		Spec:       pipelinesv1alpha1.ApplicationSpec{Project: "payments"},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app).Build()
	srv := NewPaprikaServer(c, nil, WithClock(clock.NewFake(winEnd)))

	// 1. Without a saved immutable capture, replay stays honestly NOT_CONFIGURED.
	emptyResp, err := srv.GetIncidentReplay(context.Background(), connect.NewRequest(&paprikav1.GetIncidentReplayRequest{
		Namespace:   "production",
		Application: "checkout-api",
	}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.DataState_DATA_STATE_NOT_CONFIGURED, emptyResp.Msg.GetState())
	require.False(t, emptyResp.Msg.GetKnownThenAvailable())

	// 2. Save an immutable casebook carrying distinct three-clock points.
	created, err := srv.CreateInvestigationCasebook(context.Background(), connect.NewRequest(&paprikav1.CreateInvestigationCasebookRequest{
		Namespace:                "production",
		Application:              "checkout-api",
		Project:                  "payments",
		Title:                    "Checkout timeout replay",
		WindowStartUnixMs:        winStart.UnixMilli(),
		WindowEndExclusiveUnixMs: winEnd.UnixMilli(),
		Manifest: &paprikav1.CasebookSignalManifest{
			LogsState:  paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_NOT_CAPTURED,
			LogsReason: "payment-svc heartbeat gap",
		},
		Items: []*paprikav1.CasebookEvidenceItem{
			{
				EvidenceId:               "ev-timeout",
				Kind:                     paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_FINDING,
				SourceQueryIdentity:      "evidence.checkout.timeout",
				WindowStartUnixMs:        winStart.UnixMilli(),
				WindowEndExclusiveUnixMs: winEnd.UnixMilli(),
				CapturedAtUnixMs:         winEnd.UnixMilli(),
				Summary:                  "Timeout event",
				Points: []*paprikav1.CasebookObservationPoint{
					{
						OccurredAtUnixMs:          occurred.UnixMilli(),
						CollectorObservedAtUnixMs: collectorObs.UnixMilli(),
						PaprikaReceivedAtUnixMs:   paprikaRecv.UnixMilli(),
						Label:                     "Timeout event",
					},
				},
			},
		},
	}))
	require.NoError(t, err)
	caseID := created.Msg.GetCasebook().GetCaseId()

	// 3. Known then at 09:45 -> timeout event MUST be absent (hiddenFutureCount = 1).
	at0945, err := srv.GetIncidentReplay(context.Background(), connect.NewRequest(&paprikav1.GetIncidentReplayRequest{
		Namespace:      "production",
		Application:    "checkout-api",
		CaseId:         caseID,
		Mode:           paprikav1.ReplayMode_REPLAY_MODE_KNOWN_THEN,
		PlayheadUnixMs: time.Date(2026, 11, 11, 9, 45, 0, 0, time.UTC).UnixMilli(),
	}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.DataState_DATA_STATE_OK, at0945.Msg.GetState())
	require.True(t, at0945.Msg.GetInitiallyPaused())
	require.True(t, at0945.Msg.GetKnownThenAvailable())
	require.Empty(t, at0945.Msg.GetVisibleRecords())
	require.Equal(t, int32(1), at0945.Msg.GetHiddenFutureCount())

	// 4. Known then at 09:46 -> timeout event becomes visible with all three clocks.
	at0946, err := srv.GetIncidentReplay(context.Background(), connect.NewRequest(&paprikav1.GetIncidentReplayRequest{
		Namespace:      "production",
		Application:    "checkout-api",
		CaseId:         caseID,
		Mode:           paprikav1.ReplayMode_REPLAY_MODE_KNOWN_THEN,
		PlayheadUnixMs: paprikaRecv.UnixMilli(),
	}))
	require.NoError(t, err)
	require.Len(t, at0946.Msg.GetVisibleRecords(), 1)
	rec := at0946.Msg.GetVisibleRecords()[0].GetRecord()
	require.Equal(t, occurred.UnixMilli(), rec.GetOccurredAtUnixMs())
	require.Equal(t, collectorObs.UnixMilli(), rec.GetCollectorObservedAtUnixMs())
	require.Equal(t, paprikaRecv.UnixMilli(), rec.GetPaprikaReceivedAtUnixMs())

	// 5. Event history places record at 09:44 with late-arrival label.
	evHist, err := srv.GetIncidentReplay(context.Background(), connect.NewRequest(&paprikav1.GetIncidentReplayRequest{
		Namespace:      "production",
		Application:    "checkout-api",
		CaseId:         caseID,
		Mode:           paprikav1.ReplayMode_REPLAY_MODE_EVENT_HISTORY,
		PlayheadUnixMs: paprikaRecv.UnixMilli(),
	}))
	require.NoError(t, err)
	require.Len(t, evHist.Msg.GetVisibleRecords(), 1)
	require.Equal(t, occurred.UnixMilli(), evHist.Msg.GetVisibleRecords()[0].GetPlacedAtUnixMs())
	require.Contains(t, evHist.Msg.GetVisibleRecords()[0].GetLateArrivalLabel(), "2m0s later")
}

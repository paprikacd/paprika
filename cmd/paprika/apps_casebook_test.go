package main

import (
	"bytes"
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakeCasebookClient struct {
	v1connect.PaprikaServiceClient
	detail    *paprikav1.CasebookDetail
	lastSaved *paprikav1.SaveInvestigationCasebookNotesRequest
}

func (f *fakeCasebookClient) GetInvestigationCasebook(
	_ context.Context,
	_ *connect.Request[paprikav1.GetInvestigationCasebookRequest],
) (*connect.Response[paprikav1.GetInvestigationCasebookResponse], error) {
	return connect.NewResponse(&paprikav1.GetInvestigationCasebookResponse{Casebook: f.detail}), nil
}

func (f *fakeCasebookClient) SaveInvestigationCasebookNotes(
	_ context.Context,
	req *connect.Request[paprikav1.SaveInvestigationCasebookNotesRequest],
) (*connect.Response[paprikav1.SaveInvestigationCasebookNotesResponse], error) {
	f.lastSaved = req.Msg
	return connect.NewResponse(&paprikav1.SaveInvestigationCasebookNotesResponse{Casebook: f.detail}), nil
}

func (f *fakeCasebookClient) CompareCasebookWithCurrent(
	_ context.Context,
	_ *connect.Request[paprikav1.CompareCasebookWithCurrentRequest],
) (*connect.Response[paprikav1.CompareCasebookWithCurrentResponse], error) {
	return connect.NewResponse(&paprikav1.CompareCasebookWithCurrentResponse{
		CaseId:                "case-f09",
		CaptureId:             "cap-1234",
		SavedRevision:         "f7b4d6a",
		LiveRevision:          "f7b4d6a",
		LiveSummary:           "Live checkout healthy",
		SavedCaptureUnchanged: true,
		ComparisonNotice:      "Separate current observation — does not overwrite the saved capture.",
	}), nil
}

func TestAppsCasebookCmd_GetNoteAndCompare(t *testing.T) {
	t.Parallel()

	winStart := time.Date(2026, 11, 11, 9, 41, 0, 0, time.UTC).UnixMilli()
	winEnd := time.Date(2026, 11, 11, 9, 53, 0, 0, time.UTC).UnixMilli()
	fake := &fakeCasebookClient{
		detail: &paprikav1.CasebookDetail{
			Namespace:   "production",
			Application: "checkout",
			Project:     "payments",
			CaseId:      "case-f09",
			Title:       "Checkout release investigation",
			Revision:    1,
			Capture: &paprikav1.CasebookCaptureSnapshot{
				CaptureId:                "cap-1234",
				StatusLabel:              "Saved partial snapshot",
				CapturedAtUnixMs:         winEnd,
				WindowStartUnixMs:        winStart,
				WindowEndExclusiveUnixMs: winEnd,
				Manifest: &paprikav1.CasebookSignalManifest{
					MetricObservations: 72,
					MetricTimestamps:   12,
					MetricSeries:       3,
					MetricCohorts:      2,
					TraceCount:         5,
					LogsState:          paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_NOT_CAPTURED,
					LogsReason:         "Source unavailable",
				},
				Items: []*paprikav1.CasebookEvidenceItem{
					{
						EvidenceId:          "ev-latency",
						Kind:                paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_METRIC_OBSERVATION,
						SourceQueryIdentity: "metrics.checkout.latency",
						Units:               "ms",
						Revision:            "f7b4d6a",
						Summary:             "Checkout latency elevated",
					},
				},
			},
			ImmutabilityNotice: "Part of saved evidence; this is not a live result.",
		},
	}

	outFmt := outputTable
	newCmd := func() *bytes.Buffer {
		var buf bytes.Buffer
		return &buf
	}

	// Get
	buf := newCmd()
	cmd := casebookAppCmd(context.Background(), func() (v1connect.PaprikaServiceClient, error) { return fake, nil }, func() string { return "production" }, &outFmt)
	cmd.SetOut(buf)
	cmd.SetArgs([]string{"get", "checkout", "case-f09"})
	require.NoError(t, cmd.Execute())
	require.Contains(t, buf.String(), "Saved partial snapshot")
	require.Contains(t, buf.String(), "72 metric obs")
	require.Contains(t, buf.String(), "Source unavailable")

	// Append editable note
	buf2 := newCmd()
	cmd2 := casebookAppCmd(context.Background(), func() (v1connect.PaprikaServiceClient, error) { return fake, nil }, func() string { return "production" }, &outFmt)
	cmd2.SetOut(buf2)
	cmd2.SetArgs([]string{"note", "checkout", "case-f09", "--kind", "explanation", "--body", "Release changes may contribute."})
	require.NoError(t, cmd2.Execute())
	require.NotNil(t, fake.lastSaved)
	require.Equal(t, uint32(1), fake.lastSaved.GetExpectedRevision())
	require.Len(t, fake.lastSaved.GetNotes(), 1)
	require.Equal(t, paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_CANDIDATE_EXPLANATION, fake.lastSaved.GetNotes()[0].GetKind())

	// Compare with current
	buf3 := newCmd()
	cmd3 := casebookAppCmd(context.Background(), func() (v1connect.PaprikaServiceClient, error) { return fake, nil }, func() string { return "production" }, &outFmt)
	cmd3.SetOut(buf3)
	cmd3.SetArgs([]string{"compare", "checkout", "case-f09"})
	require.NoError(t, cmd3.Execute())
	require.Contains(t, buf3.String(), "unchanged")
	require.Contains(t, buf3.String(), "does not overwrite")
}

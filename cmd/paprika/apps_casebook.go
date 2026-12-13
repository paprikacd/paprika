/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func casebookAppCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "casebook",
		Aliases: []string{"casebooks", "case"},
		Short:   "Save and inspect immutable investigation casebooks with separate editable notes",
	}
	cmd.AddCommand(
		listCasebooksCmd(ctx, clientFn, nsFn, output),
		getCasebookCmd(ctx, clientFn, nsFn, output),
		captureCasebookCmd(ctx, clientFn, nsFn, output),
		noteCasebookCmd(ctx, clientFn, nsFn, output),
		compareCasebookCmd(ctx, clientFn, nsFn, output),
	)
	return cmd
}

func listCasebooksCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list [APPLICATION]",
		Short: "List saved investigation casebooks",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			appName := ""
			if len(args) == 1 {
				appName = args[0]
			}
			res, err := client.ListInvestigationCasebooks(ctx, connect.NewRequest(&paprikav1.ListInvestigationCasebooksRequest{
				Namespace:   nsFn(),
				Application: appName,
				Project:     project,
			}))
			if err != nil {
				return fmt.Errorf("list investigation casebooks: %w", friendlyError(err))
			}
			return writeCasebookList(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Filter casebooks by Paprika project")
	return cmd
}

func getCasebookCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "get APPLICATION CASE_ID",
		Short: "Reopen a saved investigation casebook verbatim without refreshing captured evidence",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.GetInvestigationCasebook(ctx, connect.NewRequest(&paprikav1.GetInvestigationCasebookRequest{
				Namespace:   nsFn(),
				Application: args[0],
				CaseId:      args[1],
			}))
			if err != nil {
				return fmt.Errorf("get investigation casebook: %w", friendlyError(err))
			}
			return writeCasebookDetail(cmd.OutOrStdout(), *output, res.Msg.GetCasebook())
		},
	}
}

func captureCasebookCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var (
		project       string
		title         string
		narrative     string
		windowMinutes int64
	)
	cmd := &cobra.Command{
		Use:   "capture APPLICATION",
		Short: "Save a new immutable evidence capture casebook for an Application",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			now := time.Now().UTC()
			mins := windowMinutes
			if mins <= 0 {
				mins = 12
			}
			res, err := client.CreateInvestigationCasebook(ctx, connect.NewRequest(&paprikav1.CreateInvestigationCasebookRequest{
				Namespace:                nsFn(),
				Application:              args[0],
				Project:                  project,
				Title:                    title,
				Narrative:                narrative,
				WindowStartUnixMs:        now.Add(-time.Duration(mins) * time.Minute).UnixMilli(),
				WindowEndExclusiveUnixMs: now.UnixMilli(),
			}))
			if err != nil {
				return fmt.Errorf("capture investigation casebook: %w", friendlyError(err))
			}
			return writeCasebookDetail(cmd.OutOrStdout(), *output, res.Msg.GetCasebook())
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the Application")
	cmd.Flags().StringVar(&title, "title", "", "Casebook title")
	cmd.Flags().StringVar(&narrative, "narrative", "", "Editable investigation narrative")
	cmd.Flags().Int64Var(&windowMinutes, "window-minutes", 12, "Observation window length in minutes")
	return cmd
}

func noteCasebookCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var (
		kind       string
		body       string
		evidenceID string
	)
	cmd := &cobra.Command{
		Use:   "note APPLICATION CASE_ID",
		Short: "Append an editable Observation, Candidate explanation, or Next action note without altering captured evidence",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			noteKind, err := parseCasebookNoteKindFlag(kind)
			if err != nil {
				return err
			}
			if strings.TrimSpace(body) == "" {
				return errors.New("--body is required")
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			cur, err := client.GetInvestigationCasebook(ctx, connect.NewRequest(&paprikav1.GetInvestigationCasebookRequest{
				Namespace:   nsFn(),
				Application: args[0],
				CaseId:      args[1],
			}))
			if err != nil {
				return fmt.Errorf("load casebook before adding note: %w", friendlyError(err))
			}
			cb := cur.Msg.GetCasebook()
			notes := append(append([]*paprikav1.CasebookNote(nil), cb.GetNotes()...), &paprikav1.CasebookNote{
				Kind:             noteKind,
				Body:             body,
				LinkedEvidenceId: evidenceID,
			})
			saved, err := client.SaveInvestigationCasebookNotes(ctx, connect.NewRequest(&paprikav1.SaveInvestigationCasebookNotesRequest{
				Namespace:          cb.GetNamespace(),
				Application:        cb.GetApplication(),
				Project:            cb.GetProject(),
				CaseId:             cb.GetCaseId(),
				Title:              cb.GetTitle(),
				Narrative:          cb.GetNarrative(),
				SelectedEvidenceId: cb.GetSelectedEvidenceId(),
				Notes:              notes,
				ExpectedRevision:   cb.GetRevision(),
			}))
			if err != nil {
				return fmt.Errorf("save casebook note: %w", friendlyError(err))
			}
			return writeCasebookDetail(cmd.OutOrStdout(), *output, saved.Msg.GetCasebook())
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "observation", "Note type: observation, explanation, or next-action")
	cmd.Flags().StringVar(&body, "body", "", "Note text")
	cmd.Flags().StringVar(&evidenceID, "evidence-id", "", "Optional captured evidence ID referenced by this note")
	return cmd
}

func compareCasebookCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "compare APPLICATION CASE_ID",
		Short: "Run a separate live comparison without modifying the saved immutable capture",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.CompareCasebookWithCurrent(ctx, connect.NewRequest(&paprikav1.CompareCasebookWithCurrentRequest{
				Namespace:   nsFn(),
				Application: args[0],
				CaseId:      args[1],
			}))
			if err != nil {
				return fmt.Errorf("compare casebook with current: %w", friendlyError(err))
			}
			return writeCasebookComparison(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
}

func parseCasebookNoteKindFlag(raw string) (paprikav1.CasebookNoteKind, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "observation", "obs":
		return paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_OBSERVATION, nil
	case "explanation", "candidate_explanation", "candidate-explanation":
		return paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_CANDIDATE_EXPLANATION, nil
	case "next-action", "next_action", "action":
		return paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_NEXT_ACTION, nil
	default:
		return paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_UNSPECIFIED,
			fmt.Errorf("invalid --kind %q: expected observation, explanation, or next-action", raw)
	}
}

func writeCasebookList(w io.Writer, output string, msg *paprikav1.ListInvestigationCasebooksResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, msg)
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "CASE ID\tAPPLICATION\tSTATUS\tREV\tEVIDENCE\tNOTES\tTITLE"); err != nil {
		return fmt.Errorf("write casebook list header: %w", err)
	}
	for _, cb := range msg.GetCasebooks() {
		if _, err := fmt.Fprintf(tw, "%s\t%s/%s\t%s\t%d\t%d\t%d\t%s\n",
			sanitizeTerminalDisplay(cb.GetCaseId(), 32),
			sanitizeTerminalDisplay(cb.GetNamespace(), 48),
			sanitizeTerminalDisplay(cb.GetApplication(), 48),
			sanitizeTerminalDisplay(cb.GetStatusLabel(), 40),
			cb.GetRevision(),
			cb.GetEvidenceCount(),
			cb.GetNoteCount(),
			sanitizeTerminalDisplay(cb.GetTitle(), 80),
		); err != nil {
			return fmt.Errorf("write casebook list row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush casebook list: %w", err)
	}
	return nil
}

func writeCasebookDetail(w io.Writer, output string, cb *paprikav1.CasebookDetail) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, cb)
	}
	capSnap := cb.GetCapture()
	manifest := capSnap.GetManifest()
	lines := []string{
		"Case:     " + sanitizeTerminalDisplay(cb.GetTitle(), 120) + " (" + sanitizeTerminalDisplay(cb.GetCaseId(), 32) + ")",
		fmt.Sprintf("Target:   %s/%s (project=%s · rev=%d)",
			sanitizeTerminalDisplay(cb.GetNamespace(), 48),
			sanitizeTerminalDisplay(cb.GetApplication(), 48),
			sanitizeTerminalDisplay(cb.GetProject(), 48),
			cb.GetRevision()),
		"Status:   " + sanitizeTerminalDisplay(capSnap.GetStatusLabel(), 64) + " [immutable capture " + sanitizeTerminalDisplay(capSnap.GetCaptureId(), 32) + "]",
		fmt.Sprintf("Window:   [%s, %s) UTC · captured %s UTC",
			formatCasebookUTC(capSnap.GetWindowStartUnixMs()),
			formatCasebookUTC(capSnap.GetWindowEndExclusiveUnixMs()),
			formatCasebookUTC(capSnap.GetCapturedAtUnixMs())),
		fmt.Sprintf("Manifest: %d metric obs (%d timestamps x %d series x %d cohorts) · %d traces · logs=%s (%s)",
			manifest.GetMetricObservations(),
			manifest.GetMetricTimestamps(),
			manifest.GetMetricSeries(),
			manifest.GetMetricCohorts(),
			manifest.GetTraceCount(),
			casebookSignalDisplay(manifest.GetLogsState()),
			sanitizeTerminalDisplay(manifest.GetLogsReason(), 80)),
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return fmt.Errorf("write casebook header: %w", err)
		}
	}
	if err := writeCasebookEvidenceTable(w, capSnap.GetItems()); err != nil {
		return err
	}
	if err := writeCasebookNotesList(w, cb.GetNotes()); err != nil {
		return err
	}
	if note := cb.GetImmutabilityNotice(); note != "" {
		if _, err := fmt.Fprintf(w, "\nNote: %s\n", sanitizeTerminalDisplay(note, 240)); err != nil {
			return fmt.Errorf("write immutability notice: %w", err)
		}
	}
	return nil
}

func writeCasebookEvidenceTable(w io.Writer, items []*paprikav1.CasebookEvidenceItem) error {
	if len(items) == 0 {
		return nil
	}
	if _, err := fmt.Fprintln(w, "\nCaptured Evidence (Immutable):"); err != nil {
		return fmt.Errorf("write evidence heading: %w", err)
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "ID\tTYPE\tSOURCE / QUERY\tUNITS\tREVISION\tSUMMARY"); err != nil {
		return fmt.Errorf("write evidence table header: %w", err)
	}
	for _, it := range items {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			sanitizeTerminalDisplay(it.GetEvidenceId(), 24),
			casebookEvidenceKindDisplay(it.GetKind()),
			sanitizeTerminalDisplay(it.GetSourceQueryIdentity(), 48),
			sanitizeTerminalDisplay(it.GetUnits(), 16),
			sanitizeTerminalDisplay(it.GetRevision(), 16),
			sanitizeTerminalDisplay(it.GetSummary(), 80),
		); err != nil {
			return fmt.Errorf("write evidence row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush evidence table: %w", err)
	}
	return nil
}

func writeCasebookNotesList(w io.Writer, notes []*paprikav1.CasebookNote) error {
	if len(notes) == 0 {
		return nil
	}
	if _, err := fmt.Fprintln(w, "\nEditable Notes:"); err != nil {
		return fmt.Errorf("write notes heading: %w", err)
	}
	for _, n := range notes {
		if _, err := fmt.Fprintf(w, "  [%s] %s\n",
			casebookNoteKindDisplay(n.GetKind()),
			sanitizeTerminalDisplay(n.GetBody(), 240),
		); err != nil {
			return fmt.Errorf("write note line: %w", err)
		}
	}
	return nil
}

func writeCasebookComparison(w io.Writer, output string, msg *paprikav1.CompareCasebookWithCurrentResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, msg)
	}
	lines := []string{
		"Case comparison:  " + sanitizeTerminalDisplay(msg.GetCaseId(), 32) + " (capture " + sanitizeTerminalDisplay(msg.GetCaptureId(), 32) + " unchanged)",
		fmt.Sprintf("Saved vs Live:    saved_rev=%s  live_rev=%s",
			sanitizeTerminalDisplay(msg.GetSavedRevision(), 24),
			sanitizeTerminalDisplay(msg.GetLiveRevision(), 24)),
		"Live summary:     " + sanitizeTerminalDisplay(msg.GetLiveSummary(), 240),
		fmt.Sprintf("Live findings:    %d", len(msg.GetLiveFindings())),
		"Notice:           " + sanitizeTerminalDisplay(msg.GetComparisonNotice(), 240),
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return fmt.Errorf("write comparison line: %w", err)
		}
	}
	return nil
}

func formatCasebookUTC(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return time.UnixMilli(ms).UTC().Format("15:04")
}

func casebookSignalDisplay(s paprikav1.CasebookSignalState) string {
	switch s {
	case paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_CAPTURED:
		return "captured"
	case paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_TRUNCATED:
		return "truncated"
	case paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_UNAVAILABLE:
		return "unavailable"
	case paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_NOT_CAPTURED,
		paprikav1.CasebookSignalState_CASEBOOK_SIGNAL_STATE_UNSPECIFIED:
		return "not captured"
	default:
		return "not captured"
	}
}

func casebookEvidenceKindDisplay(k paprikav1.CasebookEvidenceKind) string {
	switch k {
	case paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_METRIC_OBSERVATION:
		return "metric"
	case paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_TRACE:
		return "trace"
	case paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_LOG:
		return "log"
	case paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_EVENT:
		return "event"
	case paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_FINDING,
		paprikav1.CasebookEvidenceKind_CASEBOOK_EVIDENCE_KIND_UNSPECIFIED:
		return "finding"
	default:
		return "finding"
	}
}

func casebookNoteKindDisplay(k paprikav1.CasebookNoteKind) string {
	switch k {
	case paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_OBSERVATION:
		return "Observation"
	case paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_CANDIDATE_EXPLANATION:
		return "Candidate explanation"
	case paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_NEXT_ACTION:
		return "Next action"
	case paprikav1.CasebookNoteKind_CASEBOOK_NOTE_KIND_UNSPECIFIED:
		return "Note"
	default:
		return "Note"
	}
}

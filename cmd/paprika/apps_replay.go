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

func replayAppCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var (
		project  string
		caseID   string
		mode     string
		atRFC339 string
	)
	cmd := &cobra.Command{
		Use:   "replay APPLICATION",
		Short: "Replay captured incident event history and evidence known at the time (read-only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			modeVal, err := parseReplayModeFlag(mode)
			if err != nil {
				return err
			}
			playheadMs, err := parseReplayPlayheadFlag(atRFC339)
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.GetIncidentReplay(ctx, connect.NewRequest(&paprikav1.GetIncidentReplayRequest{
				Namespace:      nsFn(),
				Application:    args[0],
				Project:        project,
				CaseId:         caseID,
				Mode:           modeVal,
				PlayheadUnixMs: playheadMs,
			}))
			if err != nil {
				return fmt.Errorf("get incident replay: %w", friendlyError(err))
			}
			return writeIncidentReplayOutput(cmd.OutOrStdout(), *output, res.Msg)
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Filter casebooks by Paprika project")
	cmd.Flags().StringVar(&caseID, "case-id", "", "Immutable casebook ID to replay (defaults to newest saved casebook)")
	cmd.Flags().StringVar(&mode, "mode", "known-then", "Replay mode: known-then or event-history")
	cmd.Flags().StringVar(&atRFC339, "at", "", "Playhead instant in RFC3339 UTC (e.g. 2026-11-11T09:46:00Z)")
	return cmd
}

func parseReplayModeFlag(raw string) (paprikav1.ReplayMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "known-then", "known_then":
		return paprikav1.ReplayMode_REPLAY_MODE_KNOWN_THEN, nil
	case "event-history", "event_history", "history":
		return paprikav1.ReplayMode_REPLAY_MODE_EVENT_HISTORY, nil
	default:
		return paprikav1.ReplayMode_REPLAY_MODE_UNSPECIFIED,
			fmt.Errorf("invalid --mode %q: expected known-then or event-history", raw)
	}
}

func parseReplayPlayheadFlag(raw string) (int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}
	parsed, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return 0, fmt.Errorf("invalid --at timestamp %q (expected RFC3339): %w", raw, err)
	}
	return parsed.UTC().UnixMilli(), nil
}

func writeIncidentReplayOutput(w io.Writer, output string, msg *paprikav1.GetIncidentReplayResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, msg)
	}
	if msg.GetState() != paprikav1.DataState_DATA_STATE_OK {
		if _, err := fmt.Fprintf(w, "Replay unavailable: %s\n", sanitizeTerminalDisplay(msg.GetUnavailableReason(), 240)); err != nil {
			return fmt.Errorf("write replay unavailable: %w", err)
		}
		return nil
	}
	if err := writeReplayHeader(w, msg); err != nil {
		return err
	}
	if err := writeReplayRecordsTable(w, msg.GetVisibleRecords()); err != nil {
		return err
	}
	return writeReplayGapsAndNotices(w, msg)
}

func writeReplayHeader(w io.Writer, msg *paprikav1.GetIncidentReplayResponse) error {
	lines := []string{
		"Scope:     " + sanitizeTerminalDisplay(msg.GetScopeLabel(), 120),
		"Case:      " + sanitizeTerminalDisplay(msg.GetCaseId(), 32) + " (capture " + sanitizeTerminalDisplay(msg.GetCaptureId(), 32) + ")",
		fmt.Sprintf("Window:    [%s, %s) UTC",
			formatReplayHHMMSS(msg.GetWindowStartUnixMs()),
			formatReplayHHMMSS(msg.GetWindowEndExclusiveUnixMs())),
		fmt.Sprintf("Mode:      %s · Paused at %s UTC (hidden future records: %d)",
			replayModeDisplay(msg.GetEffectiveMode()),
			formatReplayHHMMSS(msg.GetPlayheadUnixMs()),
			msg.GetHiddenFutureCount()),
	}
	if !msg.GetKnownThenAvailable() && msg.GetKnownThenDisabledReason() != "" {
		lines = append(lines, "Known then disabled: "+sanitizeTerminalDisplay(msg.GetKnownThenDisabledReason(), 240))
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return fmt.Errorf("write replay header: %w", err)
		}
	}
	return nil
}

func writeReplayRecordsTable(w io.Writer, records []*paprikav1.EvaluatedReplayRecord) error {
	if _, err := fmt.Fprintln(w); err != nil {
		return fmt.Errorf("write blank line: %w", err)
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "TRACK\tEVENT\tOCCURRED UTC\tCOLLECTOR OBS\tPAPRIKA RECV\tARRIVAL"); err != nil {
		return fmt.Errorf("write replay table header: %w", err)
	}
	for _, ev := range records {
		r := ev.GetRecord()
		arrival := "in-order"
		if ev.GetLateArrival() && ev.GetLateArrivalLabel() != "" {
			arrival = sanitizeTerminalDisplay(ev.GetLateArrivalLabel(), 64)
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			replayTrackDisplay(r.GetTrack()),
			sanitizeTerminalDisplay(r.GetTitle(), 56),
			formatReplayHHMMSS(r.GetOccurredAtUnixMs()),
			formatReplayHHMMSS(r.GetCollectorObservedAtUnixMs()),
			formatReplayHHMMSS(r.GetPaprikaReceivedAtUnixMs()),
			arrival,
		); err != nil {
			return fmt.Errorf("write replay row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush replay table: %w", err)
	}
	return nil
}

func writeReplayGapsAndNotices(w io.Writer, msg *paprikav1.GetIncidentReplayResponse) error {
	for _, g := range msg.GetGaps() {
		if _, err := fmt.Fprintf(w, "\nGap [%s]: %s [%s, %s) UTC — %s",
			replayTrackDisplay(g.GetTrack()),
			sanitizeTerminalDisplay(g.GetSignalName(), 48),
			formatReplayHHMMSS(g.GetStartUnixMs()),
			formatReplayHHMMSS(g.GetEndExclusiveUnixMs()),
			sanitizeTerminalDisplay(g.GetReason(), 120),
		); err != nil {
			return fmt.Errorf("write replay gap: %w", err)
		}
	}
	for _, note := range msg.GetRetrospectiveNotes() {
		if _, err := fmt.Fprintf(w, "\nNote: %s", sanitizeTerminalDisplay(note, 240)); err != nil {
			return fmt.Errorf("write retrospective note: %w", err)
		}
	}
	for _, notice := range []string{msg.GetScopeNotice(), msg.GetNoSmoothingNotice()} {
		if strings.TrimSpace(notice) == "" {
			continue
		}
		if _, err := fmt.Fprintf(w, "\nNote: %s", sanitizeTerminalDisplay(notice, 240)); err != nil {
			return fmt.Errorf("write replay notice: %w", err)
		}
	}
	if _, err := fmt.Fprintln(w); err != nil {
		return fmt.Errorf("write trailing newline: %w", err)
	}
	return nil
}

func formatReplayHHMMSS(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return time.UnixMilli(ms).UTC().Format("15:04:05")
}

func replayModeDisplay(m paprikav1.ReplayMode) string {
	if m == paprikav1.ReplayMode_REPLAY_MODE_EVENT_HISTORY {
		return "Event history"
	}
	return "Known then"
}

func replayTrackDisplay(t paprikav1.ReplayTrackKind) string {
	switch t {
	case paprikav1.ReplayTrackKind_REPLAY_TRACK_KIND_METRIC:
		return "metric"
	case paprikav1.ReplayTrackKind_REPLAY_TRACK_KIND_SERVICE:
		return "service"
	case paprikav1.ReplayTrackKind_REPLAY_TRACK_KIND_DEPLOYMENT:
		return "deployment"
	case paprikav1.ReplayTrackKind_REPLAY_TRACK_KIND_EVIDENCE,
		paprikav1.ReplayTrackKind_REPLAY_TRACK_KIND_UNSPECIFIED:
		return "evidence"
	default:
		return "evidence"
	}
}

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

func journalAppCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var releaseName, since, cursor string
	var pageSize uint32

	cmd := &cobra.Command{
		Use:   "journal NAME",
		Short: "Inspect durable causal deployment execution journal events",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sinceMs, err := parseJournalSinceFlag(since)
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.GetDeploymentExecutionJournal(ctx, connect.NewRequest(&paprikav1.GetDeploymentExecutionJournalRequest{
				Namespace:   nsFn(),
				Name:        args[0],
				ReleaseName: releaseName,
				SinceUnixMs: sinceMs,
				PageSize:    pageSize,
				Cursor:      cursor,
			}))
			if err != nil {
				return fmt.Errorf("get deployment execution journal for %s: %w", args[0], friendlyError(err))
			}
			return writeDeploymentJournal(cmd.OutOrStdout(), *output, res.Msg)
		},
	}

	cmd.Flags().StringVar(&releaseName, "release", "", "Filter journal events to a specific Release name")
	cmd.Flags().StringVar(&since, "since", "", "Filter events occurring at or after an RFC3339 timestamp or duration (e.g. 24h)")
	cmd.Flags().Uint32Var(&pageSize, "limit", 50, "Maximum events per page")
	cmd.Flags().StringVar(&cursor, "cursor", "", "Opaque pagination cursor from a previous page")
	return cmd
}

func parseJournalSinceFlag(raw string) (int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}
	if ts, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return ts.UTC().UnixMilli(), nil
	}
	if dur, err := time.ParseDuration(trimmed); err == nil && dur > 0 {
		return time.Now().UTC().Add(-dur).UnixMilli(), nil
	}
	return 0, fmt.Errorf("invalid --since value %q: expected RFC3339 timestamp or positive Go duration", raw)
}

func writeDeploymentJournal(w io.Writer, output string, j *paprikav1.GetDeploymentExecutionJournalResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, j)
	}
	if err := writeJournalHeader(w, j); err != nil {
		return err
	}
	if j.State == paprikav1.DataState_DATA_STATE_NOT_CONFIGURED {
		if err := journalPrintf(w, "Status: NOT CONFIGURED (%s)\n", j.UnavailableReason); err != nil {
			return err
		}
		return journalPrintf(w, "\nNotice: %s\n", j.ChronologyNotice)
	}
	if err := writeJournalGaps(w, j.Gaps); err != nil {
		return err
	}
	if err := writeJournalEvents(w, j.Events); err != nil {
		return err
	}
	return writeJournalFooter(w, j)
}

func writeJournalHeader(w io.Writer, j *paprikav1.GetDeploymentExecutionJournalResponse) error {
	ns, name := "", ""
	if j.Application != nil {
		ns, name = j.Application.Namespace, j.Application.Name
	}
	if err := journalPrintf(w, "Execution journal: %s/%s / %s — Recorded history\n",
		emptyOrValue(ns, "-"), emptyOrValue(name, "-"), emptyOrValue(j.ReleaseName, "all releases")); err != nil {
		return err
	}
	if j.ConfigId != "" || j.TargetLabel != "" {
		if err := journalPrintf(w, "Config: %s  Target: %s\n",
			emptyOrValue(j.ConfigId, "-"), emptyOrValue(j.TargetLabel, "-")); err != nil {
			return err
		}
	}
	if j.RetentionLimit > 0 {
		horizon := "-"
		if j.RetentionHorizonUnixMs > 0 {
			horizon = time.UnixMilli(j.RetentionHorizonUnixMs).UTC().Format(time.RFC3339)
		}
		if err := journalPrintf(w, "Retention: limit=%d  horizon=%s  evicted=%d\n",
			j.RetentionLimit, horizon, j.EvictedCount); err != nil {
			return err
		}
	}
	return nil
}

func writeJournalGaps(w io.Writer, gaps []*paprikav1.ExecutionJournalGap) error {
	if len(gaps) == 0 {
		return nil
	}
	if err := journalPrintf(w, "\nRecorder Gaps (%d):\n", len(gaps)); err != nil {
		return err
	}
	for _, g := range gaps {
		start := time.UnixMilli(g.StartAtUnixMs).UTC().Format(time.RFC3339)
		end := time.UnixMilli(g.EndAtUnixMs).UTC().Format(time.RFC3339)
		if err := journalPrintf(w, "  - [%s] %s .. %s: %s\n", g.Reason, start, end, g.Detail); err != nil {
			return err
		}
	}
	return nil
}

func writeJournalEvents(w io.Writer, events []*paprikav1.ExecutionJournalEvent) error {
	if err := journalPrintf(w, "\nEvent Ledger (%d):\n", len(events)); err != nil {
		return err
	}
	if len(events) == 0 {
		return journalPrintln(w, "  (no events recorded in this window)")
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if err := journalPrintln(tw, "TIME\tSEQ\tEVENT\tSTATUS\tCAUSAL\tRESOURCE"); err != nil {
		return err
	}
	for _, ev := range events {
		ts := time.UnixMilli(ev.OccurredAtUnixMs).UTC().Format("15:04:05Z")
		title := ev.Title
		if ev.OutOfOrder {
			title += " [out-of-order]"
		}
		if ev.Delayed {
			title += " [delayed]"
		}
		resCol := "-"
		if ev.ResourceRef != nil {
			resCol = fmt.Sprintf("%s/%s (%s)", ev.ResourceRef.Kind, ev.ResourceRef.Name, formatRetentionState(ev.ResourceRef.RetentionState))
		}
		if err := journalPrintf(tw, "%s\t#%d\t%s\t%s\t%s\t%s\n",
			ts, ev.IngestionSeq, title, formatJournalStatus(ev.Status), emptyOrValue(ev.CausalParentId, "-"), resCol); err != nil {
			return err
		}
	}
	return flushJournalTable(tw)
}

func writeJournalFooter(w io.Writer, j *paprikav1.GetDeploymentExecutionJournalResponse) error {
	if j.NextCursor != "" {
		if err := journalPrintf(w, "\nNext cursor: %s\n", j.NextCursor); err != nil {
			return err
		}
	}
	if strings.TrimSpace(j.ChronologyNotice) != "" {
		return journalPrintf(w, "\nNotice: %s\n", j.ChronologyNotice)
	}
	return nil
}

func formatJournalStatus(s paprikav1.ExecutionJournalEventStatus) string {
	switch s {
	case paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_STARTED:
		return "Started"
	case paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_PASSED:
		return "Passed"
	case paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_ELIGIBLE:
		return "Eligible"
	case paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_FAILED:
		return "Failed"
	case paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_PENDING:
		return "Pending"
	case paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_ABORTED:
		return "Aborted"
	case paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_UNKNOWN,
		paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_UNSPECIFIED:
		return "Unknown"
	default:
		return "Unknown"
	}
}

func formatRetentionState(s paprikav1.ExecutionResourceRetentionState) string {
	switch s {
	case paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_RETAINED:
		return "retained"
	case paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_EXPIRED:
		return "expired"
	case paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_MISSING_EVIDENCE:
		return "unverified"
	case paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_NOT_APPLICABLE,
		paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_UNSPECIFIED:
		return "n/a"
	default:
		return "n/a"
	}
}

func journalPrintf(w io.Writer, format string, args ...any) error {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		return fmt.Errorf("write journal output: %w", err)
	}
	return nil
}

func journalPrintln(w io.Writer, args ...any) error {
	if _, err := fmt.Fprintln(w, args...); err != nil {
		return fmt.Errorf("write journal output: %w", err)
	}
	return nil
}

func flushJournalTable(tw *tabwriter.Writer) error {
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush journal table: %w", err)
	}
	return nil
}

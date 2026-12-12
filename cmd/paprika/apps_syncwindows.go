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

func syncWindowsAppCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var stage string
	var timezone string
	var horizonStr string
	var atStr string
	var manual bool

	cmd := &cobra.Command{
		Use:   "sync-windows NAME",
		Short: "Explain sync-window decisions and forecast eligible intervals",
		Long: "Inspect the combined sync-window decision, active rules, combined blocks, and " +
			"bounded forecast of eligible automatic sync intervals for an application.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := buildSyncWindowsRequest(nsFn(), args[0], stage, timezone, horizonStr, atStr, manual)
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.GetApplicationSyncWindows(ctx, connect.NewRequest(req))
			if err != nil {
				return fmt.Errorf("get sync windows: %w", friendlyError(err))
			}
			return writeSyncWindows(cmd.OutOrStdout(), *output, res.Msg)
		},
	}

	cmd.Flags().StringVar(&stage, "stage", "", "Stage name to evaluate (defaults to the application's target stage)")
	cmd.Flags().StringVar(&timezone, "timezone", "", "IANA timezone for display (defaults to the first applicable window's timezone or UTC)")
	cmd.Flags().StringVar(&horizonStr, "horizon", "24h", "Bounded forecast horizon (e.g. 6h, 24h, 72h; max 168h)")
	cmd.Flags().StringVar(&atStr, "at", "", "Evaluation instant in RFC3339 format (defaults to server time)")
	cmd.Flags().BoolVar(&manual, "manual", false, "Preview manual override semantics (forecast intervals remain automatic policy)")
	return cmd
}

func buildSyncWindowsRequest(
	namespace, name, stage, timezone, horizonStr, atStr string,
	manual bool,
) (*paprikav1.GetApplicationSyncWindowsRequest, error) {
	req := &paprikav1.GetApplicationSyncWindowsRequest{
		Namespace: namespace,
		Name:      name,
		Stage:     stage,
		Timezone:  timezone,
		Manual:    manual,
	}
	if horizonStr != "" {
		d, err := time.ParseDuration(horizonStr)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("invalid --horizon %q: must be a positive duration", horizonStr)
		}
		req.HorizonSeconds = int64(d / time.Second)
	}
	if atStr != "" {
		t, err := time.Parse(time.RFC3339, atStr)
		if err != nil {
			return nil, fmt.Errorf("invalid --at %q: must be RFC3339 (e.g. 2026-11-11T14:25:00+11:00)", atStr)
		}
		req.EvaluatedAtUnixMs = t.UnixMilli()
	}
	return req, nil
}

type syncWindowPrinter struct {
	w   io.Writer
	err error
}

func (p *syncWindowPrinter) printf(format string, args ...any) {
	if p.err != nil {
		return
	}
	_, p.err = fmt.Fprintf(p.w, format, args...)
}

func (p *syncWindowPrinter) println(args ...any) {
	if p.err != nil {
		return
	}
	_, p.err = fmt.Fprintln(p.w, args...)
}

func writeSyncWindows(w io.Writer, format string, resp *paprikav1.GetApplicationSyncWindowsResponse) error {
	switch format {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, format, resp)
	case outputTable, "":
	default:
		return fmt.Errorf("unknown output format %q", format)
	}
	loc := loadDisplayLocation(resp.EffectiveTimezone)
	p := &syncWindowPrinter{w: w}
	writeSyncWindowSummary(p, resp, loc)
	writeSyncWindowValidationErrors(p, resp)
	writeSyncWindowRulesTable(p, resp)
	writeSyncWindowIntervalsTable(p, resp, loc)
	if resp.EligibilityNotice != "" {
		p.printf("\nNote: %s\n", resp.EligibilityNotice)
	}
	return p.err
}

func loadDisplayLocation(tz string) *time.Location {
	if tz == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

func writeSyncWindowSummary(p *syncWindowPrinter, resp *paprikav1.GetApplicationSyncWindowsResponse, loc *time.Location) {
	status := "Blocked"
	if resp.Current != nil && resp.Current.Allowed {
		status = "Eligible"
	}
	stage := resp.Stage
	if stage == "" {
		stage = "(unscoped)"
	}

	p.printf("Application:       %s/%s\n", resp.Namespace, resp.Name)
	p.printf("Stage:             %s\n", stage)
	p.printf("Timezone:          %s\n", resp.EffectiveTimezone)
	p.printf("Evaluated At:      %s (%s)\n",
		formatLocalTime(resp.EvaluatedAtUnixMs, loc),
		formatUTCTime(resp.EvaluatedAtUnixMs))
	p.printf("Status:            %s\n", status)
	writeSyncWindowForecastHighlights(p, resp, loc)
}

func writeSyncWindowForecastHighlights(p *syncWindowPrinter, resp *paprikav1.GetApplicationSyncWindowsResponse, loc *time.Location) {
	if resp.Current != nil {
		if resp.Current.Reason != "" {
			p.printf("Reason:            %s\n", resp.Current.Reason)
		}
		if resp.Current.NextTransitionUnixMs > 0 {
			p.printf("Next Transition:   %s (rule boundary hint, not necessarily eligible)\n",
				formatLocalTime(resp.Current.NextTransitionUnixMs, loc))
		}
	}
	writeSyncWindowEligibilitySummary(p, resp, loc)
	if len(resp.CombinedBlocks) > 0 {
		blocks := make([]string, len(resp.CombinedBlocks))
		for i, b := range resp.CombinedBlocks {
			blocks[i] = formatLocalRange(b.StartUnixMs, b.EndUnixMs, loc)
		}
		p.printf("Combined Blocks:   %s\n", strings.Join(blocks, ", "))
	}
}

func writeSyncWindowEligibilitySummary(p *syncWindowPrinter, resp *paprikav1.GetApplicationSyncWindowsResponse, loc *time.Location) {
	if resp.CurrentEligible != nil {
		p.printf("Current Eligible:  %s (%s)\n",
			formatLocalSpan(resp.CurrentEligible, loc),
			formatUTCSpan(resp.CurrentEligible))
	}
	if resp.NextEligible != nil {
		p.printf("Next Eligible:     %s (%s)\n",
			formatLocalSpan(resp.NextEligible, loc),
			formatUTCSpan(resp.NextEligible))
		return
	}
	if resp.Valid && (resp.Current == nil || !resp.Current.Allowed) {
		p.printf("Next Eligible:     none within forecast horizon\n")
	}
}

func writeSyncWindowValidationErrors(p *syncWindowPrinter, resp *paprikav1.GetApplicationSyncWindowsResponse) {
	if len(resp.ValidationErrors) == 0 {
		return
	}
	p.println("\nValidation Errors:")
	for _, ve := range resp.ValidationErrors {
		if ve.RuleIndex >= 0 {
			p.printf("  - rule #%d (%s): %s\n", ve.RuleIndex+1, ve.Schedule, ve.Message)
		} else {
			p.printf("  - %s\n", ve.Message)
		}
	}
}

func writeSyncWindowRulesTable(p *syncWindowPrinter, resp *paprikav1.GetApplicationSyncWindowsResponse) {
	if len(resp.Rules) == 0 {
		return
	}
	p.println("\nConfigured Rules:")
	tw := tabwriter.NewWriter(p.w, 0, 4, 2, ' ', 0)
	tp := &syncWindowPrinter{w: tw, err: p.err}
	tp.println("RULE\tKIND\tSCHEDULE\tDURATION\tTIMEZONE\tSTAGES\tAPPLIES\tVALID")
	for _, r := range resp.Rules {
		stages := "all"
		if len(r.Stages) > 0 {
			stages = strings.Join(r.Stages, ",")
		}
		validStr := "yes"
		if !r.Valid {
			validStr = "no: " + r.Error
		}
		appliesStr := "no"
		if r.AppliesToStage {
			appliesStr = "yes"
		}
		tp.printf("#%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.Index+1, r.Kind, r.Schedule, r.Duration, r.EffectiveTimezone, stages, appliesStr, validStr)
	}
	if tp.err == nil {
		tp.err = tw.Flush()
	}
	p.err = tp.err
}

func writeSyncWindowIntervalsTable(p *syncWindowPrinter, resp *paprikav1.GetApplicationSyncWindowsResponse, loc *time.Location) {
	if len(resp.Intervals) == 0 {
		return
	}
	p.println("\nForecast Intervals:")
	tw := tabwriter.NewWriter(p.w, 0, 4, 2, ' ', 0)
	tp := &syncWindowPrinter{w: tw, err: p.err}
	tp.println("INTERVAL\tUTC\tSTATUS\tREASON")
	for _, iv := range resp.Intervals {
		status := "Blocked"
		if iv.Allowed {
			status = "Eligible"
		}
		if iv.ContainsEvaluatedAt {
			status += " (now)"
		}
		tp.printf("%s\t%s\t%s\t%s\n",
			formatLocalRange(iv.StartUnixMs, iv.EndUnixMs, loc),
			formatUTCRange(iv.StartUnixMs, iv.EndUnixMs),
			status,
			iv.Reason)
	}
	if tp.err == nil {
		tp.err = tw.Flush()
	}
	p.err = tp.err
}

func formatLocalTime(unixMs int64, loc *time.Location) string {
	return time.UnixMilli(unixMs).In(loc).Format("2006-01-02 15:04 MST")
}

func formatUTCTime(unixMs int64) string {
	return time.UnixMilli(unixMs).UTC().Format("15:04 UTC")
}

func formatLocalSpan(span *paprikav1.SyncWindowSpan, loc *time.Location) string {
	return formatLocalRange(span.StartUnixMs, span.EndUnixMs, loc)
}

func formatUTCSpan(span *paprikav1.SyncWindowSpan) string {
	return formatUTCRange(span.StartUnixMs, span.EndUnixMs)
}

func formatLocalRange(startMs, endMs int64, loc *time.Location) string {
	s := time.UnixMilli(startMs).In(loc)
	e := time.UnixMilli(endMs).In(loc)
	if s.Format("2006-01-02") == e.Format("2006-01-02") {
		return fmt.Sprintf("%s %s–%s %s", s.Format("2006-01-02"), s.Format("15:04"), e.Format("15:04"), e.Format("MST"))
	}
	return fmt.Sprintf("%s – %s", s.Format("2006-01-02 15:04 MST"), e.Format("2006-01-02 15:04 MST"))
}

func formatUTCRange(startMs, endMs int64) string {
	s := time.UnixMilli(startMs).UTC()
	e := time.UnixMilli(endMs).UTC()
	if s.Format("2006-01-02") == e.Format("2006-01-02") {
		return fmt.Sprintf("%s–%s UTC", s.Format("15:04"), e.Format("15:04"))
	}
	return fmt.Sprintf("%s – %s", s.Format("2006-01-02 15:04 UTC"), e.Format("2006-01-02 15:04 UTC"))
}

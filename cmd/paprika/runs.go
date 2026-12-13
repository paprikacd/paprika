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

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func newRunsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "runs",
		Aliases: []string{"run"},
		Short:   "Inspect and control durable workflow runs, waits, and scheduling fences",
	}
	cmd.AddCommand(
		listRunsCmd(ctx, clientFn, nsFn, output),
		getRunCmd(ctx, clientFn, nsFn, output),
		pauseRunCmd(ctx, clientFn, nsFn, output),
		resumeRunCmd(ctx, clientFn, nsFn, output),
		resumeWaitCmd(ctx, clientFn, nsFn, output),
		cancelRunCmd(ctx, clientFn, nsFn, output),
	)
	return cmd
}

func listRunsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, phase string
	var onlyWaiting bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List durable workflow runs in scope",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			filterPhase := phase
			if onlyWaiting && filterPhase == "" {
				filterPhase = "waiting"
			}
			res, err := client.ListWorkflowRuns(ctx, connect.NewRequest(&paprikav1.ListWorkflowRunsRequest{
				Namespace: nsFn(),
				Project:   project,
				Phase:     filterPhase,
			}))
			if err != nil {
				return fmt.Errorf("list workflow runs: %w", friendlyError(err))
			}
			return writeWorkflowRunList(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Filter runs by Paprika project")
	cmd.Flags().StringVar(&phase, "phase", "", "Filter runs by phase (running, waiting, paused, succeeded, failed, cancelled)")
	cmd.Flags().BoolVar(&onlyWaiting, "waiting", false, "Shortcut to show only runs with active resumable waits")
	return cmd
}

func getRunCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get RUN_ID",
		Short: "Inspect pinned versions, step invocations, 3-valued decisions, waits, and replay plan for a run",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.GetWorkflowRun(ctx, connect.NewRequest(&paprikav1.GetWorkflowRunRequest{
				Namespace: nsFn(),
				Project:   project,
				RunId:     args[0],
			}))
			if err != nil {
				return fmt.Errorf("get workflow run %s: %w", args[0], friendlyError(err))
			}
			return writeWorkflowRunDetail(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the run")
	return cmd
}

func pauseRunCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, reason string
	cmd := &cobra.Command{
		Use:   "pause RUN_ID",
		Short: "Pause scheduling of new steps on a workflow run",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.HoldWorkflowRun(ctx, connect.NewRequest(&paprikav1.HoldWorkflowRunRequest{
				Namespace: nsFn(),
				Project:   project,
				RunId:     args[0],
				Reason:    reason,
			}))
			if err != nil {
				return fmt.Errorf("pause workflow run %s: %w", args[0], friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Paused workflow run %s (phase=%s, reason=%q)\n",
				res.Msg.GetRun().GetRunId(), res.Msg.GetRun().GetPhase(), res.Msg.GetRun().GetPauseReason()); err != nil {
				return fmt.Errorf("write pause summary: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the run")
	cmd.Flags().StringVar(&reason, "reason", "", "Reason for pausing scheduling")
	return cmd
}

func resumeRunCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "resume RUN_ID",
		Short: "Resume paused scheduling on a workflow run without reissuing completed calls",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ResumeWorkflowRun(ctx, connect.NewRequest(&paprikav1.ResumeWorkflowRunRequest{
				Namespace: nsFn(),
				Project:   project,
				RunId:     args[0],
			}))
			if err != nil {
				return fmt.Errorf("resume workflow run %s: %w", args[0], friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Resumed workflow run %s (phase=%s, next=%s)\n",
				res.Msg.GetRun().GetRunId(), res.Msg.GetRun().GetPhase(),
				strings.Join(res.Msg.GetRun().GetReplayPlan().GetNextSchedulableSteps(), ",")); err != nil {
				return fmt.Errorf("write resume summary: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the run")
	return cmd
}

func resumeWaitCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, waitID, token, correlationKey, resolutionJSON, receiptRef string
	var fenceEpoch int64
	cmd := &cobra.Command{
		Use:   "resume-wait RUN_ID",
		Short: "Consume a single-use wait resume token (or correlation key) under worker fencing",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ResumeWorkflowWait(ctx, connect.NewRequest(&paprikav1.ResumeWorkflowWaitRequest{
				Namespace:          nsFn(),
				Project:            project,
				RunId:              args[0],
				WaitId:             waitID,
				ResumeToken:        token,
				CorrelationKey:     correlationKey,
				ResolutionJson:     resolutionJSON,
				DecisionReceiptRef: receiptRef,
				ExpectedFenceEpoch: fenceEpoch,
			}))
			if err != nil {
				return fmt.Errorf("resume wait on run %s: %w", args[0], friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Resumed wait on %s (phase=%s, next=%s)\n",
				res.Msg.GetRun().GetRunId(), res.Msg.GetRun().GetPhase(),
				strings.Join(res.Msg.GetRun().GetReplayPlan().GetNextSchedulableSteps(), ",")); err != nil {
				return fmt.Errorf("write wait resume summary: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the run")
	cmd.Flags().StringVar(&waitID, "wait-id", "", "Wait identifier to resume")
	cmd.Flags().StringVar(&token, "token", "", "Single-use resume token")
	cmd.Flags().StringVar(&correlationKey, "correlation-key", "", "External event correlation key")
	cmd.Flags().StringVar(&resolutionJSON, "resolution-json", `{"approved":true}`, "JSON payload recorded on wait completion")
	cmd.Flags().StringVar(&receiptRef, "receipt-ref", "", "Optional #235 decision receipt reference")
	cmd.Flags().Int64Var(&fenceEpoch, "fence-epoch", 0, "Expected worker fence epoch guard")
	return cmd
}

func cancelRunCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, reason string
	cmd := &cobra.Command{
		Use:   "cancel RUN_ID",
		Short: "Cancel a workflow run, recording in-flight and uncertain operations separately from rollback",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.CancelWorkflowRun(ctx, connect.NewRequest(&paprikav1.CancelWorkflowRunRequest{
				Namespace: nsFn(),
				Project:   project,
				RunId:     args[0],
				Reason:    reason,
			}))
			if err != nil {
				return fmt.Errorf("cancel workflow run %s: %w", args[0], friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			c := res.Msg.GetRun().GetCancellation()
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Cancelled workflow run %s (inFlight=%d, uncertain=%d, rollback=%s)\n",
				res.Msg.GetRun().GetRunId(), len(c.GetInFlightSteps()), len(c.GetUncertainOutcomes()), c.GetRollbackCompensation()); err != nil {
				return fmt.Errorf("write cancel summary: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the run")
	cmd.Flags().StringVar(&reason, "reason", "", "Reason for cancelling the run")
	return cmd
}

func writeWorkflowRunList(w io.Writer, format string, resp *paprikav1.ListWorkflowRunsResponse) error {
	if format == outputJSON || format == outputYAML {
		return writeProtoOutput(w, format, resp)
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "RUN ID\tWORKFLOW\tPHASE\tSTEPS\tWAITS\tEPOCH\tINCIDENT"); err != nil {
		return fmt.Errorf("write header: %w", err)
	}
	for _, r := range resp.GetRuns() {
		wf := fmt.Sprintf("%s@v%d", r.GetWorkflowId(), r.GetWorkflowVersion())
		steps := fmt.Sprintf("%d/%d", r.GetCompletedSteps(), r.GetTotalSteps())
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%d\t%s\n",
			r.GetRunId(), wf, r.GetPhase(), steps, r.GetActiveWaits(), r.GetFenceEpoch(), r.GetIncidentId()); err != nil {
			return fmt.Errorf("write run row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush run list: %w", err)
	}
	return nil
}

func writeWorkflowRunDetail(w io.Writer, format string, resp *paprikav1.GetWorkflowRunResponse) error {
	if format == outputJSON || format == outputYAML {
		return writeProtoOutput(w, format, resp)
	}
	r := resp.GetRun()
	pw := r.GetPinnedWorkflow()
	if _, err := fmt.Fprintf(w, "Run: %s · %s v%d · phase=%s · paused=%v · epoch=%d\nScope: %s · Incident: %s\n",
		r.GetRunId(), pw.GetWorkflowId(), pw.GetVersion(), r.GetPhase(), r.GetPaused(), r.GetLease().GetFenceEpoch(),
		r.GetScopeLabel(), r.GetTrigger().GetIncidentId()); err != nil {
		return fmt.Errorf("write run header: %w", err)
	}
	if _, err := fmt.Fprintf(w, "Replay: completed=%d waiting=%d next=%d reissuedCalls=%d\n",
		len(r.GetReplayPlan().GetAlreadyCompletedSteps()),
		len(r.GetReplayPlan().GetWaitingSteps()),
		len(r.GetReplayPlan().GetNextSchedulableSteps()),
		r.GetReplayPlan().GetReissuedCallCount()); err != nil {
		return fmt.Errorf("write replay summary: %w", err)
	}
	return nil
}

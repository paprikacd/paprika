package main

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func getRolloutCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "get NAME",
		Short: "Inspect a rollout's strategy, traffic weight, and phase",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.GetRollout(ctx, connect.NewRequest(&paprikav1.GetRolloutRequest{
				Namespace: nsFn(),
				Name:      args[0],
			}))
			if err != nil {
				return fmt.Errorf("get rollout: %w", friendlyError(err))
			}
			return writeRolloutDetail(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}
}

func writeRolloutDetail(w io.Writer, output string, resp *paprikav1.GetRolloutResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	if output != outputTable {
		return fmt.Errorf("unknown output format %q", output)
	}
	r := resp.GetRollout()
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, row := range [][2]string{
		{"Name", r.GetName()},
		{"Namespace", r.GetNamespace()},
		{"Strategy", r.GetStrategyType()},
		{"Phase", r.GetPhase()},
		{"Step", strconv.Itoa(int(r.GetCurrentStep()))},
		{"Canary Weight", fmt.Sprintf("%d%%", r.GetCurrentWeight())},
		{"Stable RS", fmt.Sprintf("%s (%d ready)", r.GetStableRs(), r.GetStableReadyReplicas())},
		{"Canary RS", fmt.Sprintf("%s (%d ready)", r.GetCanaryRs(), r.GetCanaryReadyReplicas())},
		{"Paused", strconv.FormatBool(r.GetPaused())},
		{"Aborted", strconv.FormatBool(r.GetAbort())},
		{"Message", r.GetMessage()},
	} {
		if _, err := fmt.Fprintf(tw, "%s:\t%s\n", row[0], row[1]); err != nil {
			return fmt.Errorf("write rollout detail: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush rollout detail: %w", err)
	}
	return nil
}

func holdRolloutCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var reason string
	var duration time.Duration
	cmd := &cobra.Command{
		Use:   "hold NAME",
		Short: "Hold automatic progression on an active rollout",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			var expiresAt int64
			if duration > 0 {
				expiresAt = time.Now().Add(duration).UnixMilli()
			}
			resp, err := client.HoldRollout(ctx, connect.NewRequest(&paprikav1.HoldRolloutRequest{
				Namespace:       nsFn(),
				Name:            args[0],
				Reason:          reason,
				ExpiresAtUnixMs: expiresAt,
			}))
			if err != nil {
				return fmt.Errorf("hold rollout: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, resp.Msg)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Held rollout %s (phase=%s)\n", args[0], resp.Msg.GetRollout().GetPhase()); err != nil {
				return fmt.Errorf("write hold result: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "Reason for holding the rollout")
	cmd.Flags().DurationVar(&duration, "duration", 0, "Optional hold duration (e.g. 30m, 2h)")
	return cmd
}

func resumeRolloutCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "resume NAME",
		Short: "Resume a held or paused rollout",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.ResumeRollout(ctx, connect.NewRequest(&paprikav1.ResumeRolloutRequest{
				Namespace: nsFn(),
				Name:      args[0],
				Reason:    reason,
			}))
			if err != nil {
				return fmt.Errorf("resume rollout: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, resp.Msg)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Resumed rollout %s (phase=%s)\n", args[0], resp.Msg.GetRollout().GetPhase()); err != nil {
				return fmt.Errorf("write resume result: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "Reason for resuming the rollout")
	return cmd
}

func historyRolloutCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var limit uint32
	var stage string
	cmd := &cobra.Command{
		Use:   "history [APPLICATION]",
		Short: "List historical rollout executions and outcomes",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			req := &paprikav1.ListRolloutHistoryRequest{
				Namespace: stringPtr(nsFn()),
				PageSize:  limit,
			}
			if len(args) == 1 {
				req.Applications = []*paprikav1.FleetObjectKey{{Namespace: nsFn(), Name: args[0]}}
			}
			if stage != "" {
				req.Stages = []string{stage}
			}
			resp, err := client.ListRolloutHistory(ctx, connect.NewRequest(req))
			if err != nil {
				return fmt.Errorf("list rollout history: %w", friendlyError(err))
			}
			return writeRolloutHistory(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}
	cmd.Flags().Uint32Var(&limit, "limit", 25, "Maximum number of history entries")
	cmd.Flags().StringVar(&stage, "stage", "", "Filter by stage name")
	return cmd
}

func writeRolloutHistory(w io.Writer, output string, resp *paprikav1.ListRolloutHistoryResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "APPLICATION\tSTAGE\tSTRATEGY\tOUTCOME\tWEIGHT\tREVISION"); err != nil {
		return fmt.Errorf("write history header: %w", err)
	}
	for _, e := range resp.GetEntries() {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d%%\t%s\n",
			e.GetApplication().GetName(), e.GetStage(), e.GetStrategy(),
			e.GetOutcome().String(), e.GetFinalWeight(), e.GetRevision()); err != nil {
			return fmt.Errorf("write history row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush history table: %w", err)
	}
	return nil
}

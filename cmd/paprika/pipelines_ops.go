package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func getPipelineCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "get NAME",
		Short: "Inspect a pipeline and its step statuses",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.GetPipeline(ctx, connect.NewRequest(&paprikav1.GetPipelineRequest{
				Name:      args[0],
				Namespace: nsFn(),
			}))
			if err != nil {
				return fmt.Errorf("get pipeline: %w", friendlyError(err))
			}
			return writePipelineDetail(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}
}

func writePipelineDetail(w io.Writer, output string, resp *paprikav1.GetPipelineResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	if output != outputTable {
		return fmt.Errorf("unknown output format %q", output)
	}
	p := resp.GetPipeline()
	if _, err := fmt.Fprintf(w, "Pipeline: %s/%s  Phase: %s  Steps: %d\n",
		p.GetNamespace(), p.GetName(), p.GetPhase(), len(p.GetSteps())); err != nil {
		return fmt.Errorf("write pipeline summary: %w", err)
	}
	return writePipelineStepsTable(w, p)
}

func writePipelineStepsTable(w io.Writer, p *paprikav1.Pipeline) error {
	statusByStep := make(map[string]string, len(p.GetStepStatuses()))
	for _, st := range p.GetStepStatuses() {
		statusByStep[st.GetName()] = st.GetPhase()
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "STEP\tPHASE\tIMAGE"); err != nil {
		return fmt.Errorf("write steps header: %w", err)
	}
	for _, st := range p.GetSteps() {
		phase := statusByStep[st.GetName()]
		if phase == "" {
			phase = "Pending"
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\n", st.GetName(), phase, st.GetImage()); err != nil {
			return fmt.Errorf("write step row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush steps table: %w", err)
	}
	return nil
}

func logsPipelineCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var step string
	var tail int32
	cmd := &cobra.Command{
		Use:   "logs NAME",
		Short: "Fetch logs for a pipeline step",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if step == "" {
				return errors.New("--step is required")
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.GetStepLogs(ctx, connect.NewRequest(&paprikav1.GetStepLogsRequest{
				PipelineName:      args[0],
				PipelineNamespace: nsFn(),
				StepName:          step,
				TailLines:         tail,
			}))
			if err != nil {
				return fmt.Errorf("get pipeline step logs: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, resp.Msg)
			}
			if _, err := io.WriteString(cmd.OutOrStdout(), resp.Msg.GetLogs()); err != nil {
				return fmt.Errorf("write step logs: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&step, "step", "", "Step name (required)")
	cmd.Flags().Int32Var(&tail, "tail", 500, "Number of trailing log lines")
	return cmd
}

func cancelPipelineCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "cancel NAME",
		Short: "Cancel a running pipeline",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.CancelPipeline(ctx, connect.NewRequest(&paprikav1.CancelPipelineRequest{
				Name:      args[0],
				Namespace: nsFn(),
			}))
			if err != nil {
				return fmt.Errorf("cancel pipeline: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, resp.Msg)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Cancelled pipeline %s\n", args[0]); err != nil {
				return fmt.Errorf("write cancel result: %w", err)
			}
			return nil
		},
	}
}

func skipPipelineStepCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var step string
	cmd := &cobra.Command{
		Use:   "skip NAME",
		Short: "Skip a pipeline step",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if step == "" {
				return errors.New("--step is required")
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.SkipStep(ctx, connect.NewRequest(&paprikav1.SkipStepRequest{
				PipelineName:      args[0],
				PipelineNamespace: nsFn(),
				StepName:          step,
			}))
			if err != nil {
				return fmt.Errorf("skip step: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, resp.Msg)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Skipped step %s on pipeline %s\n", step, args[0]); err != nil {
				return fmt.Errorf("write skip result: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&step, "step", "", "Step name to skip (required)")
	return cmd
}

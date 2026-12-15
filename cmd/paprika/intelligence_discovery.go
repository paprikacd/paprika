package main

import (
	"context"
	"fmt"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1/intelligencev1connect"
)

func attachIntelligenceDiscoverySubcommands(
	ctx context.Context,
	intelCmd *cobra.Command,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) {
	intelCmd.AddCommand(
		newIntelMissionsCmd(ctx, clientFn, nsFn, outputFmt),
		newIntelResilienceCmd(ctx, clientFn, nsFn, outputFmt),
		newIntelAITracesCmd(ctx, clientFn, nsFn, outputFmt),
	)
}

func newIntelMissionsCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) *cobra.Command {
	var project, objective string
	cmd := &cobra.Command{
		Use:   "missions",
		Short: "Compile an adaptive mission dashboard draft from an investigation objective (#274)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return err
			}
			res, err := client.CompileMissionDashboard(ctx, connect.NewRequest(&intelligencev1.CompileMissionDashboardRequest{
				Namespace: nsFn(), Project: project, Objective: objective,
			}))
			if err != nil {
				return fmt.Errorf("compile mission dashboard: %w", friendlyError(err))
			}
			if *outputFmt != "" && *outputFmt != outputTable {
				return writeProtoOutput(cmd.OutOrStdout(), *outputFmt, res.Msg)
			}
			p := res.Msg.GetPlan()
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s draft_only=%t auto_saved=%t widgets=%d repairs=%d\n",
				p.GetPlanId(), p.GetDraftOnly(), p.GetAutoSaved(), len(p.GetWidgets()), len(p.GetRepairs())); err != nil {
				return fmt.Errorf("write mission summary: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project name (defaults to all authorized projects)")
	cmd.Flags().StringVar(&objective, "objective", "Investigate service latency and release health", "Investigation objective")
	return cmd
}

func newIntelResilienceCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "resilience",
		Short: "Rank emerging resilience risks and bounded experiments (#275)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return err
			}
			res, err := client.GetResilienceRiskWorkspace(ctx, connect.NewRequest(&intelligencev1.GetResilienceRiskWorkspaceRequest{
				Namespace: nsFn(), Project: project,
			}))
			if err != nil {
				return fmt.Errorf("get resilience risk workspace: %w", friendlyError(err))
			}
			if *outputFmt != "" && *outputFmt != outputTable {
				return writeProtoOutput(cmd.OutOrStdout(), *outputFmt, res.Msg)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 2, 2, ' ', 0)
			if _, err := fmt.Fprintln(tw, "RANK\tKIND\tCLASS\tOWNER\tCONCERN"); err != nil {
				return fmt.Errorf("write resilience header: %w", err)
			}
			for _, c := range res.Msg.GetWorkspace().GetConcerns() {
				if _, err := fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", c.GetRank(), c.GetEpistemicKind(), c.GetRiskClass(), c.GetSourceOwner(), c.GetTitle()); err != nil {
					return fmt.Errorf("write resilience row: %w", err)
				}
			}
			if err := tw.Flush(); err != nil {
				return fmt.Errorf("flush resilience table: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project name (defaults to all authorized projects)")
	return cmd
}

func newIntelAITracesCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "ai-traces",
		Short: "Inspect AI workload traces across retrieval, models, tools, cost, and evaluations (#276)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return err
			}
			res, err := client.GetAIWorkloadTraceFixture(ctx, connect.NewRequest(&intelligencev1.GetAIWorkloadTraceFixtureRequest{
				Namespace: nsFn(), Project: project,
			}))
			if err != nil {
				return fmt.Errorf("get AI workload trace fixture: %w", friendlyError(err))
			}
			if *outputFmt != "" && *outputFmt != outputTable {
				return writeProtoOutput(cmd.OutOrStdout(), *outputFmt, res.Msg)
			}
			ws := res.Msg.GetWorkspace()
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s app=%s latency=%.0fms cost=$%.4f raw_prompts=%t spans=%d\n",
				ws.GetTraceId(), ws.GetApplication(), ws.GetTotalLatencyMs(), ws.GetBilledCostUsd(), ws.GetPrivacyPolicy().GetRawPromptsCaptured(), len(ws.GetSpans())); err != nil {
				return fmt.Errorf("write ai trace summary: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project name (defaults to all authorized projects)")
	return cmd
}

package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1/intelligencev1connect"
)

func attachIntelligenceAIOpsSubcommands(
	ctx context.Context,
	intelCmd *cobra.Command,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) {
	intelCmd.AddCommand(
		newIntelAtlasCmd(ctx, clientFn, nsFn, outputFmt),
		newIntelRecoveryCmd(ctx, clientFn, nsFn, outputFmt),
		newIntelAgentOpsCmd(ctx, clientFn, nsFn, outputFmt),
		newIntelMemoryCmd(ctx, clientFn, nsFn, outputFmt),
	)
}

func newIntelAtlasCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) *cobra.Command {
	var project, mode, timeLabel, selectedID string
	cmd := &cobra.Command{
		Use:   "atlas",
		Short: "Inspect the temporal system atlas in observed, historical, or scenario mode (#270)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return err
			}
			res, err := client.GetTemporalSystemAtlas(ctx, connect.NewRequest(&intelligencev1.GetTemporalSystemAtlasRequest{
				Namespace: nsFn(), Project: project, Mode: mode, SelectedTimeLabel: timeLabel, SelectedIdentityId: selectedID,
			}))
			if err != nil {
				return fmt.Errorf("get temporal system atlas: %w", friendlyError(err))
			}
			return writeAtlasOutput(cmd.OutOrStdout(), *outputFmt, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project name (defaults to all authorized projects)")
	cmd.Flags().StringVar(&mode, "mode", "observed", "Atlas mode (observed|historical|scenario)")
	cmd.Flags().StringVar(&timeLabel, "at", "", "Historical time-lens label (HH:MM UTC)")
	cmd.Flags().StringVar(&selectedID, "service", "", "Selected service identity")
	return cmd
}

func writeAtlasOutput(out io.Writer, format string, msg *intelligencev1.GetTemporalSystemAtlasResponse) error {
	if format != "" && format != outputTable {
		return writeProtoOutput(out, format, msg)
	}
	a := msg.GetAtlas()
	if _, err := fmt.Fprintf(out, "%s [%s · %s] %s\n", a.GetAtlasId(), a.GetMode(), a.GetSelectedTimeLabel(), a.GetHeadline()); err != nil {
		return fmt.Errorf("write atlas header: %w", err)
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "SERVICE\tGROUP\tOWNER\tSTATE\tREADING"); err != nil {
		return fmt.Errorf("write atlas columns: %w", err)
	}
	for _, n := range a.GetNodes() {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", n.GetName(), n.GetDomainGroup(), n.GetOwnerTeam(), n.GetTelemetryState(), n.GetPrimaryReading()); err != nil {
			return fmt.Errorf("write atlas row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush atlas table: %w", err)
	}
	return nil
}

type intelDualActionSpec struct {
	use        string
	short      string
	flagName   string
	flagUsage  string
	runAction  func(context.Context, intelligencev1connect.IntelligenceServiceClient, io.Writer, string, string, string, string) error
	runDefault func(context.Context, intelligencev1connect.IntelligenceServiceClient, io.Writer, string, string, string) error
}

func newIntelDualActionCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
	spec *intelDualActionSpec,
) *cobra.Command {
	var project, actionArg string
	cmd := &cobra.Command{
		Use:   spec.use,
		Short: spec.short,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return err
			}
			if strings.TrimSpace(actionArg) != "" {
				return spec.runAction(ctx, client, cmd.OutOrStdout(), *outputFmt, nsFn(), project, actionArg)
			}
			return spec.runDefault(ctx, client, cmd.OutOrStdout(), *outputFmt, nsFn(), project)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project name (defaults to all authorized projects)")
	cmd.Flags().StringVar(&actionArg, spec.flagName, "", spec.flagUsage)
	return cmd
}

func newIntelRecoveryCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) *cobra.Command {
	return newIntelDualActionCmd(ctx, clientFn, nsFn, outputFmt, &intelDualActionSpec{
		use:        "recovery",
		short:      "Compare recovery plans with explicit assumptions or prepare a #267 handoff (#271)",
		flagName:   "prepare-handoff",
		flagUsage:  "Prepare #267 handoff contract for plan ID without dispatching",
		runAction:  runIntelRecoveryHandoff,
		runDefault: runIntelRecoveryList,
	})
}

func runIntelRecoveryHandoff(
	ctx context.Context,
	client intelligencev1connect.IntelligenceServiceClient,
	out io.Writer,
	format, ns, project, planID string,
) error {
	res, err := client.PrepareRecoveryHandoff(ctx, connect.NewRequest(&intelligencev1.PrepareRecoveryHandoffRequest{
		Namespace: ns, Project: project, PlanId: planID,
	}))
	if err != nil {
		return fmt.Errorf("prepare recovery handoff: %w", friendlyError(err))
	}
	if format != "" && format != outputTable {
		return writeProtoOutput(out, format, res.Msg)
	}
	h := res.Msg.GetHandoff()
	if _, err := fmt.Fprintf(out, "Handoff %s plan=%s@%s hash=%s dispatched=%t revalidate=%t\n",
		h.GetHandoffId(), h.GetPlanId(), h.GetPlanVersion(), h.GetPlanHash(), h.GetEffectDispatched(), h.GetRevalidationRequiredAtDispatch()); err != nil {
		return fmt.Errorf("write handoff summary: %w", err)
	}
	return nil
}

func runIntelRecoveryList(
	ctx context.Context,
	client intelligencev1connect.IntelligenceServiceClient,
	out io.Writer,
	format, ns, project string,
) error {
	res, err := client.GetRecoveryRehearsal(ctx, connect.NewRequest(&intelligencev1.GetRecoveryRehearsalRequest{
		Namespace: ns, Project: project,
	}))
	if err != nil {
		return fmt.Errorf("get recovery rehearsal: %w", friendlyError(err))
	}
	if format != "" && format != outputTable {
		return writeProtoOutput(out, format, res.Msg)
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "BRANCH\tPLAN\tCHANGE\tDIRECTION\tOPEN QUESTION"); err != nil {
		return fmt.Errorf("write recovery header: %w", err)
	}
	for _, c := range res.Msg.GetWorkspace().GetCandidates() {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", c.GetBranchCode(), c.GetTitle(), c.GetChangeSummary(), c.GetExpectedDirection(), c.GetOpenQuestion()); err != nil {
			return fmt.Errorf("write recovery row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush recovery table: %w", err)
	}
	return nil
}

func newIntelAgentOpsCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) *cobra.Command {
	var project, caseID, steerAction, streamID string
	var extraBudget int32
	cmd := &cobra.Command{
		Use:   "agent-ops",
		Short: "Supervise agent investigation streams, conflicts, budgets, and steering (#272)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return err
			}
			board, outcomes, err := fetchOrSteerAgentOpsBoard(ctx, client, nsFn(), project, caseID, steerAction, streamID, extraBudget)
			if err != nil {
				return err
			}
			if *outputFmt != "" && *outputFmt != outputTable {
				return writeProtoOutput(cmd.OutOrStdout(), *outputFmt, board)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s state=%s budget=%d/%d conflicts=%d\n",
				board.GetBoardId(), board.GetRunState(), board.GetQueryBudgetUsed(), board.GetQueryBudgetLimit(), len(board.GetConflicts())); err != nil {
				return fmt.Errorf("write agent ops header: %w", err)
			}
			for _, outcome := range outcomes {
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s changed=%t %s\n", outcome.GetStreamId(), outcome.GetChanged(), outcome.GetMessage()); err != nil {
					return fmt.Errorf("write agent ops outcome: %w", err)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project name (defaults to all authorized projects)")
	cmd.Flags().StringVar(&caseID, "case", "", "Optional incident case ID")
	cmd.Flags().StringVar(&steerAction, "steer", "", "Steering action (pause_run|redirect_scope|cancel_branch)")
	cmd.Flags().StringVar(&streamID, "stream", "", "Stream ID to act on (required for cancel_branch; default is every one the action fits)")
	cmd.Flags().Int32Var(&extraBudget, "extra-budget", 0, "Questions to add to each agent task with redirect_scope")
	return cmd
}

func fetchOrSteerAgentOpsBoard(
	ctx context.Context,
	client intelligencev1connect.IntelligenceServiceClient,
	ns, project, caseID, steerAction, streamID string,
	extraBudget int32,
) (*intelligencev1.AgentOpsSupervisionBoard, []*intelligencev1.AgentOpsSteeringOutcome, error) {
	if strings.TrimSpace(steerAction) != "" {
		res, err := client.SteerAgentOps(ctx, connect.NewRequest(&intelligencev1.SteerAgentOpsRequest{
			Namespace: ns, Project: project, IncidentCaseId: caseID, Action: steerAction, StreamId: streamID, ExtraBudget: extraBudget,
		}))
		if err != nil {
			return nil, nil, fmt.Errorf("steer agent ops: %w", friendlyError(err))
		}
		return res.Msg.GetBoard(), res.Msg.GetOutcomes(), nil
	}
	res, err := client.GetAgentOpsBoard(ctx, connect.NewRequest(&intelligencev1.GetAgentOpsBoardRequest{
		Namespace: ns, Project: project, IncidentCaseId: caseID,
	}))
	if err != nil {
		return nil, nil, fmt.Errorf("get agent ops board: %w", friendlyError(err))
	}
	return res.Msg.GetBoard(), nil, nil
}

func newIntelMemoryCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) *cobra.Command {
	return newIntelDualActionCmd(ctx, clientFn, nsFn, outputFmt, &intelDualActionSpec{
		use:        "memory",
		short:      "Retrieve incident precedent and promote evidence-backed investigation template drafts (#273)",
		flagName:   "promote-template",
		flagUsage:  "Promote precedent ID into an unpublished investigation template draft",
		runAction:  runIntelMemoryPromote,
		runDefault: runIntelMemoryList,
	})
}

func runIntelMemoryPromote(
	ctx context.Context,
	client intelligencev1connect.IntelligenceServiceClient,
	out io.Writer,
	format, ns, project, precedentID string,
) error {
	res, err := client.PromotePrecedentTemplateDraft(ctx, connect.NewRequest(&intelligencev1.PromotePrecedentTemplateDraftRequest{
		Namespace: ns, Project: project, PrecedentId: precedentID,
	}))
	if err != nil {
		return fmt.Errorf("promote precedent template draft: %w", friendlyError(err))
	}
	if format != "" && format != outputTable {
		return writeProtoOutput(out, format, res.Msg)
	}
	d := res.Msg.GetDraft()
	if _, err := fmt.Fprintf(out, "Created draft %s from %s (published=%t auto_enabled=%t)\n",
		d.GetTemplateId(), d.GetSourcePrecedentId(), d.GetPublished(), d.GetAutoEnabled()); err != nil {
		return fmt.Errorf("write template draft summary: %w", err)
	}
	return nil
}

func runIntelMemoryList(
	ctx context.Context,
	client intelligencev1connect.IntelligenceServiceClient,
	out io.Writer,
	format, ns, project string,
) error {
	res, err := client.GetIncidentMemory(ctx, connect.NewRequest(&intelligencev1.GetIncidentMemoryRequest{
		Namespace: ns, Project: project,
	}))
	if err != nil {
		return fmt.Errorf("get incident memory: %w", friendlyError(err))
	}
	if format != "" && format != outputTable {
		return writeProtoOutput(out, format, res.Msg)
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "CASE\tANALOGY\tCHANGE\tWAIT\tDATABASE\tCOHORT"); err != nil {
		return fmt.Errorf("write memory header: %w", err)
	}
	for _, p := range res.Msg.GetWorkspace().GetRetrievedPrecedents() {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			p.GetCaseId(), p.GetAnalogyStrength(), p.GetChangeSummary(), p.GetApplicationWait(), p.GetDatabaseSummary(), p.GetAffectedCohort()); err != nil {
			return fmt.Errorf("write memory row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush memory table: %w", err)
	}
	return nil
}

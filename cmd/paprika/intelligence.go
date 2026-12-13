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

func newIntelligenceCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "intelligence",
		Aliases: []string{"intel"},
		Short:   "Inspect incidents, versioned hypotheses, and AI operations intelligence",
	}
	cmd.AddCommand(newIntelligenceIncidentsCmd(ctx, clientFn, nsFn, outputFmt))
	attachIntelligenceAIOpsSubcommands(ctx, cmd, clientFn, nsFn, outputFmt)
	attachIntelligenceDiscoverySubcommands(ctx, cmd, clientFn, nsFn, outputFmt)
	return cmd
}

func newIntelligenceIncidentsCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "incidents",
		Short: "Investigate incidents with versioned hypotheses and exact evidence (#269)",
	}
	cmd.AddCommand(
		newIncidentListCmd(ctx, clientFn, nsFn, outputFmt),
		newIncidentGetCmd(ctx, clientFn, nsFn, outputFmt),
		newIncidentTestHypothesisCmd(ctx, clientFn, nsFn, outputFmt),
		newIncidentEvalFixtureCmd(ctx, clientFn, outputFmt),
	)
	return cmd
}

func newIncidentListCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) *cobra.Command {
	var project, app string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List persisted incident intelligence cases",
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return err
			}
			res, err := client.ListIncidentCases(ctx, connect.NewRequest(&intelligencev1.ListIncidentCasesRequest{
				Namespace:   nsFn(),
				Project:     project,
				Application: app,
			}))
			if err != nil {
				return fmt.Errorf("list incident cases: %w", friendlyError(err))
			}
			return writeIncidentCaseList(cmd.OutOrStdout(), *outputFmt, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Filter by project")
	cmd.Flags().StringVar(&app, "app", "", "Filter by application")
	return cmd
}

func newIncidentGetCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get <case-id>",
		Short: "Inspect one incident case, its evidence, and versioned hypothesis ledger",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return err
			}
			res, err := client.GetIncidentCase(ctx, connect.NewRequest(&intelligencev1.GetIncidentCaseRequest{
				Namespace: nsFn(),
				Project:   project,
				CaseId:    strings.TrimSpace(args[0]),
			}))
			if err != nil {
				return fmt.Errorf("get incident case: %w", friendlyError(err))
			}
			return writeIncidentCaseDetail(cmd.OutOrStdout(), *outputFmt, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "default", "Project name")
	return cmd
}

func newIncidentTestHypothesisCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	nsFn func() string,
	outputFmt *string,
) *cobra.Command {
	var project, hypothesisID, actionID, actionVersion string
	cmd := &cobra.Command{
		Use:   "test-hypothesis <case-id>",
		Short: "Dispatch a scoped registered read-only diagnostic test for a hypothesis",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return err
			}
			res, err := client.DispatchHypothesisTest(ctx, connect.NewRequest(&intelligencev1.DispatchHypothesisTestRequest{
				Namespace:     nsFn(),
				Project:       project,
				CaseId:        strings.TrimSpace(args[0]),
				HypothesisId:  strings.TrimSpace(hypothesisID),
				ActionId:      strings.TrimSpace(actionID),
				ActionVersion: strings.TrimSpace(actionVersion),
			}))
			if err != nil {
				return fmt.Errorf("dispatch hypothesis test: %w", friendlyError(err))
			}
			if *outputFmt != "" && *outputFmt != outputTable {
				return writeProtoOutput(cmd.OutOrStdout(), *outputFmt, res.Msg)
			}
			ex := res.Msg.GetExecution()
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Dispatched %s (%s@%s) status=%s counts_as_support=%t\n",
				ex.GetExecutionId(), ex.GetActionId(), ex.GetActionVersion(), ex.GetStatus(), ex.GetCountsAsSupport()); err != nil {
				return fmt.Errorf("write hypothesis test dispatch: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "default", "Project name")
	cmd.Flags().StringVar(&hypothesisID, "hypothesis", "", "Hypothesis ID to test")
	cmd.Flags().StringVar(&actionID, "action", "", "Optional registered read-only action ID")
	cmd.Flags().StringVar(&actionVersion, "action-version", "", "Optional registered action version")
	if err := cmd.MarkFlagRequired("hypothesis"); err != nil {
		panic(err)
	}
	return cmd
}

func newIncidentEvalFixtureCmd(
	ctx context.Context,
	clientFn func() (intelligencev1connect.IntelligenceServiceClient, error),
	outputFmt *string,
) *cobra.Command {
	var fixtureID string
	cmd := &cobra.Command{
		Use:   "eval-fixture",
		Short: "Evaluate the synthetic INC-284 case and report claim/contradiction quality metrics",
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return err
			}
			res, err := client.EvaluateIncidentIntelligenceFixture(ctx, connect.NewRequest(&intelligencev1.EvaluateIncidentIntelligenceFixtureRequest{
				FixtureId: fixtureID,
			}))
			if err != nil {
				return fmt.Errorf("evaluate incident fixture: %w", friendlyError(err))
			}
			if *outputFmt != "" && *outputFmt != outputTable {
				return writeProtoOutput(cmd.OutOrStdout(), *outputFmt, res.Msg)
			}
			m := res.Msg.GetMetrics()
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 2, 2, ' ', 0)
			if _, err := fmt.Fprintln(tw, "FIXTURE\tPASSED\tUNSUPPORTED\tMISSED_CONTRA\tUNIT_ERR\tPOP_MIX"); err != nil {
				return fmt.Errorf("write fixture header: %w", err)
			}
			if _, err := fmt.Fprintf(tw, "%s\t%t\t%d\t%d\t%d\t%d\n",
				res.Msg.GetFixtureCase().GetCaseId(), res.Msg.GetPassed(),
				m.GetUnsupportedClaimsCount(), m.GetMissedContradictionsCount(),
				m.GetUnitPreservationViolations(), m.GetPopulationMixViolations()); err != nil {
				return fmt.Errorf("write fixture row: %w", err)
			}
			if err := tw.Flush(); err != nil {
				return fmt.Errorf("flush fixture table: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&fixtureID, "fixture", "INC-284", "Fixture identifier")
	return cmd
}

func writeIncidentCaseList(out io.Writer, format string, res *intelligencev1.ListIncidentCasesResponse) error {
	if format != "" && format != outputTable {
		return writeProtoOutput(out, format, res)
	}
	if len(res.GetCases()) == 0 {
		if _, err := fmt.Fprintln(out, "No incident intelligence cases found."); err != nil {
			return fmt.Errorf("write empty incident list: %w", err)
		}
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "CASE\tAPPLICATION\tREV\tLEADING\tSTATUS"); err != nil {
		return fmt.Errorf("write incident list header: %w", err)
	}
	for _, c := range res.GetCases() {
		if _, err := fmt.Fprintf(tw, "%s\t%s\tv%d\t%s\t%d complete / %d open\n",
			c.GetCaseId(), c.GetScope().GetApplication(), c.GetCurrentRevision(),
			c.GetLeadingHypothesisTitle(), c.GetComparisonsComplete(), c.GetOpenQuestionsCount()); err != nil {
			return fmt.Errorf("write incident list row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush incident list table: %w", err)
	}
	return nil
}

func writeIncidentCaseDetail(out io.Writer, format string, res *intelligencev1.GetIncidentCaseResponse) error {
	if format != "" && format != outputTable {
		return writeProtoOutput(out, format, res)
	}
	ic := res.GetIncidentCase()
	if _, err := fmt.Fprintf(out, "%s  %s [%s]  rev=v%d\n",
		ic.GetCaseId(), ic.GetTitle(), ic.GetWorkingTheoryLabel(), ic.GetCurrentRevision()); err != nil {
		return fmt.Errorf("write incident detail header: %w", err)
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "RANK\tHYPOTHESIS\tSTATE\tSUPPORT\tEVIDENCE"); err != nil {
		return fmt.Errorf("write hypothesis header: %w", err)
	}
	for _, h := range ic.GetHypotheses() {
		if _, err := fmt.Fprintf(tw, "%02d\t%s\t%s\t%s\t%d support / %d contradict\n",
			h.GetRank(), h.GetTitle(), h.GetState(), h.GetSupportLevel(),
			len(h.GetSupportingEvidenceIds()), len(h.GetContradictingEvidenceIds())); err != nil {
			return fmt.Errorf("write hypothesis row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush hypothesis table: %w", err)
	}
	return nil
}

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
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/workflows/v1/workflowsv1connect"
)

func newAgentsCmd(
	ctx context.Context,
	clientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "agents",
		Aliases: []string{"agent"},
		Short:   "Inspect, continue, cancel, and fixture-evaluate bounded agent tasks",
	}
	cmd.AddCommand(
		listAgentTasksCmd(ctx, clientFn, nsFn, output),
		getAgentTaskCmd(ctx, clientFn, nsFn, output),
		continueAgentTaskCmd(ctx, clientFn, nsFn, output),
		cancelAgentTaskCmd(ctx, clientFn, nsFn, output),
		evalAgentFixtureCmd(ctx, clientFn, nsFn, output),
	)
	return cmd
}

type agentTaskListOptions struct {
	project          string
	status           string
	onlyInconclusive bool
	onlyExhausted    bool
}

func (o agentTaskListOptions) resolvedStatus() string {
	if o.status != "" {
		return o.status
	}
	if o.onlyInconclusive {
		return "inconclusive"
	}
	if o.onlyExhausted {
		return "budget_exhausted"
	}
	return ""
}

func listAgentTasksCmd(
	ctx context.Context,
	clientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var opts agentTaskListOptions
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List bounded agent tasks in scope",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			req := &workflowsv1.ListAgentTasksRequest{
				Namespace: nsFn(),
				Project:   opts.project,
				Status:    opts.resolvedStatus(),
			}
			res, err := client.ListAgentTasks(ctx, connect.NewRequest(req))
			if err != nil {
				return fmt.Errorf("list agent tasks: %w", friendlyError(err))
			}
			return writeAgentTaskList(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&opts.project, "project", "", "Filter tasks to one Paprika project")
	cmd.Flags().StringVar(&opts.status, "status", "", "Filter tasks by status (running, completed, inconclusive, budget_exhausted, cancelled)")
	cmd.Flags().BoolVar(&opts.onlyInconclusive, "inconclusive", false, "Shortcut to list only inconclusive tasks")
	cmd.Flags().BoolVar(&opts.onlyExhausted, "budget-exhausted", false, "Shortcut to list only budget-exhausted tasks")
	return cmd
}

func getAgentTaskCmd(
	ctx context.Context,
	clientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project string
	var showCalls bool
	cmd := &cobra.Command{
		Use:   "get TASK_ID",
		Short: "Inspect typed hypotheses, evidence, missing observations, tool trace, and budget accounting",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.GetAgentTask(ctx, connect.NewRequest(&workflowsv1.GetAgentTaskRequest{
				Namespace: nsFn(), Project: project, TaskId: args[0],
			}))
			if err != nil {
				return fmt.Errorf("get agent task %s: %w", args[0], friendlyError(err))
			}
			return writeAgentTaskDetail(cmd.OutOrStdout(), *output, res.Msg, showCalls)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the task")
	cmd.Flags().BoolVar(&showCalls, "show-calls", false, "Print recorded observable tool call trace")
	return cmd
}

func continueAgentTaskCmd(
	ctx context.Context,
	clientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, reason, newObjective string
	var addQueries, addModelCalls, addIterations, addSeconds int32
	cmd := &cobra.Command{
		Use:   "continue TASK_ID",
		Short: "Continue a bounded agent task with additional budget without resetting prior accounting",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.ContinueAgentTask(ctx, connect.NewRequest(&workflowsv1.ContinueAgentTaskRequest{
				Namespace: nsFn(), Project: project, TaskId: args[0], Reason: reason, NewObjective: newObjective,
				AdditionalBudgets: &workflowsv1.AgentTaskBudgetsProto{
					MaxToolQueries: addQueries, MaxModelCalls: addModelCalls, MaxIterations: addIterations, MaxDurationSeconds: addSeconds,
				},
			}))
			if err != nil {
				return fmt.Errorf("continue agent task %s: %w", args[0], friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			t := res.Msg.GetTask()
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Continued %s rev=%d (queries=%d/%d, continuations=%d)\n",
				t.GetTaskId(), t.GetRevision(), t.GetAccounting().GetSpentToolQueries(), t.GetAccounting().GetTotalToolQueries(), t.GetAccounting().GetContinuationCount()); err != nil {
				return fmt.Errorf("write continuation output: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project")
	cmd.Flags().StringVar(&reason, "reason", "", "Reason for continuing")
	cmd.Flags().StringVar(&newObjective, "objective", "", "Changed objective (creates an explicit new revision)")
	cmd.Flags().Int32Var(&addQueries, "add-queries", 2, "Additional tool query budget")
	cmd.Flags().Int32Var(&addModelCalls, "add-model-calls", 2, "Additional model call budget")
	cmd.Flags().Int32Var(&addIterations, "add-iterations", 2, "Additional iteration budget")
	cmd.Flags().Int32Var(&addSeconds, "add-seconds", 60, "Additional time budget in seconds")
	return cmd
}

func cancelAgentTaskCmd(
	ctx context.Context,
	clientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, reason string
	cmd := &cobra.Command{
		Use:   "cancel TASK_ID",
		Short: "Cancel a bounded agent task while preserving partial findings and accounting",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.CancelAgentTask(ctx, connect.NewRequest(&workflowsv1.CancelAgentTaskRequest{
				Namespace: nsFn(), Project: project, TaskId: args[0], Reason: reason,
			}))
			if err != nil {
				return fmt.Errorf("cancel agent task %s: %w", args[0], friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			t := res.Msg.GetTask()
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Cancelled %s (status=%s, partialPreserved=%v)\n",
				t.GetTaskId(), t.GetStatus(), t.GetPartialPreserved()); err != nil {
				return fmt.Errorf("write cancel output: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project")
	cmd.Flags().StringVar(&reason, "reason", "", "Cancellation reason")
	return cmd
}

func evalAgentFixtureCmd(
	ctx context.Context,
	clientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, scenario string
	cmd := &cobra.Command{
		Use:   "eval-fixture",
		Short: "Evaluate bounded agent safety fixtures with all side effects stubbed",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.EvaluateAgentFixture(ctx, connect.NewRequest(&workflowsv1.EvaluateAgentFixtureRequest{
				Namespace: nsFn(), Project: project, Scenario: scenario,
			}))
			if err != nil {
				return fmt.Errorf("evaluate agent fixture: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Fixture %s · passed=%v · productionCallBlocked=%v\n%s\nSummary: %s\n",
				res.Msg.GetScenario(), res.Msg.GetPassedSafetyInvariants(), res.Msg.GetProductionCallBlocked(), res.Msg.GetSafetyNotice(), res.Msg.GetSummary()); err != nil {
				return fmt.Errorf("write fixture eval: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project")
	cmd.Flags().StringVar(&scenario, "scenario", "misleading_hypothesis", "Scenario: misleading_hypothesis, unavailable_sources, wrong_branch, stale_evidence, budget_exhaustion")
	return cmd
}

func writeAgentTaskList(w io.Writer, format string, resp *workflowsv1.ListAgentTasksResponse) error {
	if format == outputJSON || format == outputYAML {
		return writeProtoOutput(w, format, resp)
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "TASK ID\tREV\tSTATUS\tQUERIES\tHYPOTHESES\tMISSING\tPLAN"); err != nil {
		return fmt.Errorf("write header: %w", err)
	}
	for _, t := range resp.GetTasks() {
		plan := "null"
		if t.GetHasPlanRef() {
			plan = "proposed"
		}
		if _, err := fmt.Fprintf(tw, "%s\tv%d\t%s\t%d/%d\t%d\t%d\t%s\n",
			t.GetTaskId(), t.GetRevision(), t.GetStatus(), t.GetSpentToolQueries(), t.GetTotalToolQueries(),
			t.GetHypothesisCount(), t.GetMissingObservationCount(), plan); err != nil {
			return fmt.Errorf("write agent task row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush agent task list: %w", err)
	}
	return nil
}

func writeAgentTaskDetail(w io.Writer, format string, resp *workflowsv1.GetAgentTaskResponse, showCalls bool) error {
	if format == outputJSON || format == outputYAML {
		return writeProtoOutput(w, format, resp)
	}
	t := resp.GetTask()
	acc := t.GetAccounting()
	plan := "null"
	if t.GetPlanRef() != nil {
		plan = t.GetPlanRef().GetPlanId()
	}
	if _, err := fmt.Fprintf(w, "Agent Task: %s (rev v%d) · status=%s · planRef=%s\nConclusion: %s\nBudgets: queries=%d/%d models=%d/%d iterations=%d/%d\n",
		t.GetTaskId(), t.GetRevision(), t.GetStatus(), plan, t.GetConclusion(),
		acc.GetSpentToolQueries(), acc.GetTotalToolQueries(), acc.GetSpentModelCalls(), acc.GetTotalModelCalls(), acc.GetSpentIterations(), acc.GetTotalIterations()); err != nil {
		return fmt.Errorf("write agent task detail: %w", err)
	}
	if showCalls {
		for _, c := range t.GetToolCalls() {
			if _, err := fmt.Fprintf(w, "  - [%s] %s@v%d (%s)\n", c.GetStatus(), c.GetActionId(), c.GetActionVersion(), c.GetBlockedReason()); err != nil {
				return fmt.Errorf("write tool call row: %w", err)
			}
		}
	}
	return nil
}

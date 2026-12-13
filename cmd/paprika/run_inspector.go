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

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/workflows/v1/workflowsv1connect"
)

func attachRunInspectorSubcommands(
	ctx context.Context,
	runsCmd *cobra.Command,
	wfClientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error),
	nsFn func() string,
	output *string,
) {
	ri := &runInspectorCLI{ctx: ctx, clientFn: wfClientFn, nsFn: nsFn, output: output}
	runsCmd.AddCommand(
		ri.inspectCmd(),
		ri.testRecordedInputsCmd(),
		ri.forkCmd(),
		ri.promoteTemplateCmd(),
	)
}

type runInspectorCLI struct {
	ctx      context.Context
	clientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error)
	nsFn     func() string
	output   *string
}

func (r *runInspectorCLI) inspectCmd() *cobra.Command {
	var project, pageToken string
	var pageSize int32
	cmd := &cobra.Command{
		Use:   "inspect RUN_ID",
		Short: "Read-only Run Inspector: authored node positions, exact I/O, waits, linked artifacts, and paged journal",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := r.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.GetRunInspector(r.ctx, connect.NewRequest(&workflowsv1.GetRunInspectorRequest{
				Namespace: r.nsFn(), Project: project, RunId: args[0], PageSize: pageSize, PageToken: pageToken,
			}))
			if err != nil {
				return fmt.Errorf("inspect run %s: %w", args[0], friendlyError(err))
			}
			if *r.output != "" && *r.output != "table" {
				return writeProtoOutput(cmd.OutOrStdout(), *r.output, res.Msg)
			}
			m := res.Msg
			_, werr := fmt.Fprintf(cmd.OutOrStdout(),
				"Run %s  phase=%s  pinned=%s@v%d  newer_draft=r%d  dispatched_live=%d\nJournal: %s (total=%d, next=%q)\n%s\n",
				m.GetRunId(), m.GetPhase(), m.GetPinnedWorkflowId(), m.GetPinnedWorkflowVersion(),
				m.GetNewerDraftRevision(), m.GetDispatchedLiveCalls(),
				m.GetJournalPage().GetCompleteness(), m.GetJournalPage().GetTotalEvents(), m.GetJournalPage().GetNextPageToken(),
				m.GetDraftIsolationNotice())
			if werr != nil {
				return fmt.Errorf("write run inspector output: %w", werr)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project")
	cmd.Flags().Int32Var(&pageSize, "page-size", 25, "Journal event page size")
	cmd.Flags().StringVar(&pageToken, "page-token", "", "Opaque pagination token for #246 journal")
	return cmd
}

func (r *runInspectorCLI) testRecordedInputsCmd() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "test-inputs RUN_ID",
		Short: "Test recorded inputs in dry stub mode (production calls blocked)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := r.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.TestRunRecordedInputs(r.ctx, connect.NewRequest(&workflowsv1.TestRunRecordedInputsRequest{
				Namespace: r.nsFn(), Project: project, RunId: args[0],
			}))
			if err != nil {
				return fmt.Errorf("test recorded inputs for %s: %w", args[0], friendlyError(err))
			}
			if *r.output != "" && *r.output != "table" {
				return writeProtoOutput(cmd.OutOrStdout(), *r.output, res.Msg)
			}
			_, werr := fmt.Fprintf(cmd.OutOrStdout(), "Recorded-input test for %s: production_blocked=%t dispatched_live=%d steps=%d\n%s\n",
				res.Msg.GetSourceRunId(), res.Msg.GetProductionBlocked(), res.Msg.GetDispatchedLive(),
				len(res.Msg.GetSteps()), res.Msg.GetSafetyNotice())
			if werr != nil {
				return fmt.Errorf("write test-inputs output: %w", werr)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project")
	return cmd
}

func (r *runInspectorCLI) forkCmd() *cobra.Command {
	var project, newRunID string
	cmd := &cobra.Command{
		Use:   "fork SOURCE_RUN_ID",
		Short: "Fork a historical run into a brand-new durable run with fresh identities",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := r.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.ForkWorkflowRun(r.ctx, connect.NewRequest(&workflowsv1.ForkWorkflowRunRequest{
				Namespace: r.nsFn(), Project: project, SourceRunId: args[0], NewRunId: newRunID,
			}))
			if err != nil {
				return fmt.Errorf("fork run %s: %w", args[0], friendlyError(err))
			}
			if *r.output != "" && *r.output != "table" {
				return writeProtoOutput(cmd.OutOrStdout(), *r.output, res.Msg)
			}
			_, werr := fmt.Fprintf(cmd.OutOrStdout(), "Forked %s -> %s (fresh_invocations=%d)\n%s\n",
				res.Msg.GetSourceRunId(), res.Msg.GetForkedRunId(), res.Msg.GetFreshInvocationCount(), res.Msg.GetForkBoundaryNotice())
			if werr != nil {
				return fmt.Errorf("write fork output: %w", werr)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project")
	cmd.Flags().StringVar(&newRunID, "new-run-id", "", "Optional identifier seed for the forked run")
	return cmd
}

func (r *runInspectorCLI) promoteTemplateCmd() *cobra.Command {
	var project, draftID, title string
	cmd := &cobra.Command{
		Use:   "promote-template SOURCE_RUN_ID",
		Short: "Promote a historical run into an unpublished, disabled Workflow Studio template draft",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := r.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.PromoteRunToTemplateDraft(r.ctx, connect.NewRequest(&workflowsv1.PromoteRunToTemplateDraftRequest{
				Namespace: r.nsFn(), Project: project, SourceRunId: args[0], DraftWorkflowId: draftID, Title: title,
			}))
			if err != nil {
				return fmt.Errorf("promote run %s to template draft: %w", args[0], friendlyError(err))
			}
			if *r.output != "" && *r.output != "table" {
				return writeProtoOutput(cmd.OutOrStdout(), *r.output, res.Msg)
			}
			_, werr := fmt.Fprintf(cmd.OutOrStdout(), "Created draft template %s r%d (published=%t, auto_enabled=%t)\n%s\n",
				res.Msg.GetDraftWorkflowId(), res.Msg.GetDraftRevision(), res.Msg.GetPublished(), res.Msg.GetAutoEnabled(), res.Msg.GetBoundaryNotice())
			if werr != nil {
				return fmt.Errorf("write promote-template output: %w", werr)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project")
	cmd.Flags().StringVar(&draftID, "draft-id", "", "Target Workflow Studio draft workflow ID")
	cmd.Flags().StringVar(&title, "title", "", "Optional title for the new draft template")
	return cmd
}

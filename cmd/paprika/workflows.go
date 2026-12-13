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
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"

	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/workflows/v1/workflowsv1connect"
)

func newWorkflowsCmd(
	ctx context.Context,
	clientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	wf := &workflowCLI{ctx: ctx, clientFn: clientFn, nsFn: nsFn, output: output}
	cmd := &cobra.Command{
		Use:     "workflows",
		Aliases: []string{"workflow", "wf"},
		Short:   "Author, validate, test, propose AI diffs for, and publish immutable workflow versions",
	}
	cmd.AddCommand(
		wf.listCommand(),
		wf.getCommand(),
		wf.saveCommand(),
		wf.publishCommand(),
		wf.proposeCommand(),
		wf.testCommand(),
	)
	return cmd
}

type workflowCLI struct {
	ctx      context.Context
	clientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error)
	nsFn     func() string
	output   *string
}

func (w *workflowCLI) listCommand() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List workflow definitions and their draft / published versions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := w.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.ListWorkflowDefinitions(w.ctx, connect.NewRequest(&workflowsv1.ListWorkflowDefinitionsRequest{
				Namespace: w.nsFn(),
				Project:   project,
			}))
			if err != nil {
				return fmt.Errorf("list workflow definitions: %w", friendlyError(err))
			}
			return writeWorkflowDefList(cmd.OutOrStdout(), *w.output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Filter workflow definitions to one Paprika project")
	return cmd
}

func (w *workflowCLI) getCommand() *cobra.Command {
	var project string
	var showSource bool
	cmd := &cobra.Command{
		Use:   "get WORKFLOW_ID",
		Short: "Inspect canonical workflow draft, diagnostics, last valid snapshot, and immutable versions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := w.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.GetWorkflowDefinition(w.ctx, connect.NewRequest(&workflowsv1.GetWorkflowDefinitionRequest{
				Namespace:  w.nsFn(),
				Project:    project,
				WorkflowId: args[0],
			}))
			if err != nil {
				return fmt.Errorf("get workflow %s: %w", args[0], friendlyError(err))
			}
			return writeWorkflowDefDetail(cmd.OutOrStdout(), *w.output, res.Msg, showSource)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the workflow")
	cmd.Flags().BoolVar(&showSource, "source", false, "Print canonical JSON source alongside summary")
	return cmd
}

func (w *workflowCLI) saveCommand() *cobra.Command {
	var project, filePath string
	var expectedRevision int32
	cmd := &cobra.Command{
		Use:   "save WORKFLOW_ID",
		Short: "Save a canonical workflow draft from JSON (retains invalid work with revision guards)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec, err := readWorkflowGraphFile(filePath)
			if err != nil {
				return err
			}
			client, err := w.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.SaveWorkflowDraft(w.ctx, connect.NewRequest(&workflowsv1.SaveWorkflowDraftRequest{
				Namespace:        w.nsFn(),
				Project:          project,
				WorkflowId:       args[0],
				ExpectedRevision: expectedRevision,
				Draft:            spec,
			}))
			if err != nil {
				return fmt.Errorf("save workflow draft %s: %w", args[0], friendlyError(err))
			}
			if *w.output != "" && *w.output != "table" {
				return writeProtoOutput(cmd.OutOrStdout(), *w.output, res.Msg)
			}
			if res.Msg.GetConflict() {
				return fmt.Errorf("draft revision conflict: %s (server revision %d)", res.Msg.GetConflictMessage(), res.Msg.GetServerRevision())
			}
			wf := res.Msg.GetWorkflow()
			_, werr := fmt.Fprintf(cmd.OutOrStdout(), "Saved %s draft r%d (valid=%t, diagnostics=%d, last_valid=r%d)\n",
				wf.GetWorkflowId(), wf.GetDraftRevision(), wf.GetDraftValidation().GetValid(),
				len(wf.GetDraftValidation().GetDiagnostics()), wf.GetLastValidRevision())
			if werr != nil {
				return fmt.Errorf("write workflow save summary: %w", werr)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the workflow")
	cmd.Flags().StringVar(&filePath, "file", "", "Path to canonical workflow graph JSON file")
	cmd.Flags().Int32Var(&expectedRevision, "expected-revision", 0, "Optimistic concurrency revision guard")
	return cmd
}

func (w *workflowCLI) publishCommand() *cobra.Command {
	var project, releaseNote string
	var expectedRevision int32
	cmd := &cobra.Command{
		Use:   "publish WORKFLOW_ID",
		Short: "Validate and publish an immutable workflow version (does not modify running executions)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := w.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.PublishWorkflowVersion(w.ctx, connect.NewRequest(&workflowsv1.PublishWorkflowVersionRequest{
				Namespace:        w.nsFn(),
				Project:          project,
				WorkflowId:       args[0],
				ExpectedRevision: expectedRevision,
				ReleaseNote:      releaseNote,
			}))
			if err != nil {
				return fmt.Errorf("publish workflow %s: %w", args[0], friendlyError(err))
			}
			if *w.output != "" && *w.output != "table" {
				return writeProtoOutput(cmd.OutOrStdout(), *w.output, res.Msg)
			}
			pub := res.Msg.GetPublished()
			_, werr := fmt.Fprintf(cmd.OutOrStdout(), "Published %s v%d (%s)\n%s\n",
				args[0], pub.GetVersion(), pub.GetDigest(), res.Msg.GetDraftBoundaryNote())
			if werr != nil {
				return fmt.Errorf("write publish summary: %w", werr)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the workflow")
	cmd.Flags().Int32Var(&expectedRevision, "expected-revision", 0, "Expected draft revision to publish")
	cmd.Flags().StringVar(&releaseNote, "note", "", "Release note for the published version")
	return cmd
}

func (w *workflowCLI) proposeCommand() *cobra.Command {
	var project, prompt string
	cmd := &cobra.Command{
		Use:   "propose WORKFLOW_ID",
		Short: "Generate an inspectable AI graph diff proposal (draft-only until explicitly applied)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := w.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.ProposeWorkflowDiff(w.ctx, connect.NewRequest(&workflowsv1.ProposeWorkflowDiffRequest{
				Namespace:  w.nsFn(),
				Project:    project,
				WorkflowId: args[0],
				Prompt:     prompt,
			}))
			if err != nil {
				return fmt.Errorf("propose workflow diff %s: %w", args[0], friendlyError(err))
			}
			if *w.output != "" && *w.output != "table" {
				return writeProtoOutput(cmd.OutOrStdout(), *w.output, res.Msg)
			}
			return writeWorkflowProposal(cmd.OutOrStdout(), res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the workflow")
	cmd.Flags().StringVar(&prompt, "prompt", "", "Natural-language authoring change to propose")
	return cmd
}

func (w *workflowCLI) testCommand() *cobra.Command {
	var project, branch, draftFile string
	cmd := &cobra.Command{
		Use:   "test WORKFLOW_ID",
		Short: "Run a non-mutating stubbed draft preview (blocks production calls)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := &workflowsv1.TestWorkflowDraftRequest{
				Namespace:      w.nsFn(),
				Project:        project,
				WorkflowId:     args[0],
				BranchScenario: branch,
			}
			if strings.TrimSpace(draftFile) != "" {
				spec, err := readWorkflowGraphFile(draftFile)
				if err != nil {
					return err
				}
				req.DraftOverride = spec
			}
			client, err := w.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.TestWorkflowDraft(w.ctx, connect.NewRequest(req))
			if err != nil {
				return fmt.Errorf("test workflow draft %s: %w", args[0], friendlyError(err))
			}
			if *w.output != "" && *w.output != "table" {
				return writeProtoOutput(cmd.OutOrStdout(), *w.output, res.Msg)
			}
			return writeWorkflowTestPreview(cmd.OutOrStdout(), res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the workflow")
	cmd.Flags().StringVar(&branch, "branch", "true", "Simulated condition branch scenario (true|false|unknown)")
	cmd.Flags().StringVar(&draftFile, "file", "", "Optional local workflow graph JSON file to preview without saving")
	return cmd
}

func readWorkflowGraphFile(path string) (*workflowsv1.WorkflowGraphSpecProto, error) {
	cleaned := filepath.Clean(strings.TrimSpace(path))
	if cleaned == "" || cleaned == "." {
		return nil, errors.New("--file is required")
	}
	raw, err := os.ReadFile(cleaned)
	if err != nil {
		return nil, fmt.Errorf("read workflow draft file %s: %w", cleaned, err)
	}
	var spec workflowsv1.WorkflowGraphSpecProto
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(raw, &spec); err != nil {
		return nil, fmt.Errorf("parse workflow graph JSON: %w", err)
	}
	return &spec, nil
}

func writeWorkflowDefList(out io.Writer, format string, res *workflowsv1.ListWorkflowDefinitionsResponse) error {
	if format != "" && format != "table" {
		return writeProtoOutput(out, format, res)
	}
	if len(res.GetWorkflows()) == 0 {
		if _, err := fmt.Fprintln(out, "No workflow definitions found."); err != nil {
			return fmt.Errorf("write empty workflow list: %w", err)
		}
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "WORKFLOW\tTITLE\tDRAFT\tPUBLISHED\tVALID\tNODES"); err != nil {
		return fmt.Errorf("write workflow table header: %w", err)
	}
	for _, wf := range res.GetWorkflows() {
		if _, err := fmt.Fprintf(tw, "%s\t%s\tr%d\tv%d\t%t\t%d\n",
			wf.GetWorkflowId(), wf.GetTitle(), wf.GetDraftRevision(),
			wf.GetLatestPublishedVersion(), wf.GetDraftValid(), wf.GetNodeCount()); err != nil {
			return fmt.Errorf("write workflow row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush workflow table: %w", err)
	}
	return nil
}

func writeWorkflowDefDetail(out io.Writer, format string, res *workflowsv1.GetWorkflowDefinitionResponse, showSource bool) error {
	if format != "" && format != "table" {
		return writeProtoOutput(out, format, res)
	}
	wf := res.GetWorkflow()
	if _, err := fmt.Fprintf(out, "Workflow: %s (%s)\nDraft: r%d (based on v%d)  Valid: %t  LastValid: r%d  Published: %d\n",
		wf.GetWorkflowId(), wf.GetDraft().GetTitle(), wf.GetDraftRevision(), wf.GetBasedOnVersion(),
		wf.GetDraftValidation().GetValid(), wf.GetLastValidRevision(), len(wf.GetPublishedVersions())); err != nil {
		return fmt.Errorf("write workflow header: %w", err)
	}
	for _, d := range wf.GetDraftValidation().GetDiagnostics() {
		if _, err := fmt.Fprintf(out, "  [%s] %s (%s): %s\n", d.GetSeverity(), d.GetCode(), d.GetNodeId(), d.GetMessage()); err != nil {
			return fmt.Errorf("write diagnostic: %w", err)
		}
	}
	if showSource {
		raw, err := (protojson.MarshalOptions{Multiline: true, Indent: "  "}).Marshal(wf.GetDraft())
		if err != nil {
			return fmt.Errorf("marshal draft JSON: %w", err)
		}
		if _, err := fmt.Fprintf(out, "\n%s\n", string(raw)); err != nil {
			return fmt.Errorf("write draft source: %w", err)
		}
	}
	return nil
}

func writeWorkflowProposal(out io.Writer, res *workflowsv1.ProposeWorkflowDiffResponse) error {
	if _, err := fmt.Fprintf(out, "Proposal %s (base r%d): %s\n%s\n",
		res.GetProposalId(), res.GetBaseDraftRevision(), res.GetSummary(), res.GetBoundaryNotice()); err != nil {
		return fmt.Errorf("write proposal header: %w", err)
	}
	for _, c := range res.GetChanges() {
		if _, err := fmt.Fprintf(out, "  [%s/%s] %s: %s\n", c.GetCategory(), c.GetOperation(), c.GetTargetId(), c.GetSummary()); err != nil {
			return fmt.Errorf("write proposal change: %w", err)
		}
	}
	return nil
}

func writeWorkflowTestPreview(out io.Writer, res *workflowsv1.TestWorkflowDraftResponse) error {
	if _, err := fmt.Fprintf(out, "Test preview %s (r%d, branch=%s, valid=%t, production_blocked=%t)\n%s\n",
		res.GetWorkflowId(), res.GetDraftRevision(), res.GetBranchScenario(), res.GetValid(),
		res.GetProductionBlocked(), res.GetSafetyNotice()); err != nil {
		return fmt.Errorf("write test preview header: %w", err)
	}
	for _, s := range res.GetSteps() {
		if _, err := fmt.Fprintf(out, "  - %s [%s]: %s (%s)\n", s.GetNodeId(), s.GetKind(), s.GetStatus(), s.GetSummary()); err != nil {
			return fmt.Errorf("write test step: %w", err)
		}
	}
	return nil
}

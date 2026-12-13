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
	"strings"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func newActionsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "actions",
		Aliases: []string{"action"},
		Short:   "Inspect, draft, publish, and fixture-test typed reusable workflow actions",
	}
	cmd.AddCommand(
		listActionsCmd(ctx, clientFn, nsFn, output),
		adaptersActionsCmd(ctx, clientFn, nsFn, output),
		getActionCmd(ctx, clientFn, nsFn, output),
		draftActionCmd(ctx, clientFn, nsFn, output),
		publishActionCmd(ctx, clientFn, nsFn, output),
		testActionCmd(ctx, clientFn, nsFn, output),
	)
	return cmd
}

func listActionsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, executor string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List reusable typed workflow actions and honest adapter availability",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ListWorkflowActions(ctx, connect.NewRequest(&paprikav1.ListWorkflowActionsRequest{
				Namespace: nsFn(),
				Project:   project,
				Executor:  executor,
			}))
			if err != nil {
				return fmt.Errorf("list workflow actions: %w", friendlyError(err))
			}
			return writeWorkflowActionList(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Filter actions to one Paprika project")
	cmd.Flags().StringVar(&executor, "executor", "", "Filter actions by executor adapter (native, kubernetes_job)")
	return cmd
}

func adaptersActionsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "adapters",
		Short: "Report supported and unavailable workflow action execution adapters",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ListWorkflowActions(ctx, connect.NewRequest(&paprikav1.ListWorkflowActionsRequest{
				Namespace: nsFn(),
				Project:   project,
			}))
			if err != nil {
				return fmt.Errorf("discover action adapters: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			return writeAdapterDiscoveryTable(cmd.OutOrStdout(), res.Msg.GetAdapters())
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project scope")
	return cmd
}

func getActionCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project string
	var version int32
	cmd := &cobra.Command{
		Use:   "get ACTION_ID",
		Short: "Inspect a typed workflow action contract, capabilities, and immutable versions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.GetWorkflowAction(ctx, connect.NewRequest(&paprikav1.GetWorkflowActionRequest{
				Namespace: nsFn(),
				Project:   project,
				ActionId:  args[0],
				Version:   version,
			}))
			if err != nil {
				return fmt.Errorf("get workflow action %s: %w", args[0], friendlyError(err))
			}
			return writeWorkflowActionDetail(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the action")
	cmd.Flags().Int32Var(&version, "version", 0, "Inspect a specific immutable published version")
	return cmd
}

func draftActionCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, specFile, expectedRevision string
	cmd := &cobra.Command{
		Use:   "draft ACTION_ID",
		Short: "Create or update a mutable action draft without altering published versions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(specFile) == "" {
				return errors.New("--spec-file is required")
			}
			raw, err := os.ReadFile(specFile) //nolint:gosec // CLI reads user-specified action spec file path.
			if err != nil {
				return fmt.Errorf("read spec file %s: %w", specFile, err)
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.SaveWorkflowActionDraft(ctx, connect.NewRequest(&paprikav1.SaveWorkflowActionDraftRequest{
				Namespace:        nsFn(),
				Project:          project,
				ActionId:         args[0],
				ExpectedRevision: expectedRevision,
				SpecJson:         string(raw),
			}))
			if err != nil {
				return fmt.Errorf("save workflow action draft %s: %w", args[0], friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			return writeDraftSaveSummary(cmd.OutOrStdout(), res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the action")
	cmd.Flags().StringVar(&specFile, "spec-file", "", "Path to JSON ActionContractSpec file")
	cmd.Flags().StringVar(&expectedRevision, "expected-revision", "", "Expected revision guard for optimistic concurrency")
	return cmd
}

func publishActionCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, expectedRevision, summary string
	cmd := &cobra.Command{
		Use:   "publish ACTION_ID",
		Short: "Publish a validated draft as an immutable versioned action contract",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.PublishWorkflowActionVersion(ctx, connect.NewRequest(&paprikav1.PublishWorkflowActionVersionRequest{
				Namespace:        nsFn(),
				Project:          project,
				ActionId:         args[0],
				ExpectedRevision: expectedRevision,
				Summary:          summary,
			}))
			if err != nil {
				return fmt.Errorf("publish workflow action %s: %w", args[0], friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			ver := res.Msg.GetPublishedVersion()
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Published %s v%d (immutable, digest=%s)\n", args[0], ver.GetVersion(), ver.GetDigest()); err != nil {
				return fmt.Errorf("write publish summary: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the action")
	cmd.Flags().StringVar(&expectedRevision, "expected-revision", "", "Expected revision guard for optimistic concurrency")
	cmd.Flags().StringVar(&summary, "summary", "", "Human summary recorded on the immutable published version")
	return cmd
}

func testActionCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, scenario, connectionID, inputsJSON, outputsJSON string
	var version int32
	var useDraft bool
	cmd := &cobra.Command{
		Use:   "test ACTION_ID",
		Short: "Run a strictly stubbed fixture scenario (never calls production)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.TestWorkflowActionFixture(ctx, connect.NewRequest(&paprikav1.TestWorkflowActionFixtureRequest{
				Namespace:            nsFn(),
				Project:              project,
				ActionId:             args[0],
				Version:              version,
				UseDraft:             useDraft,
				Scenario:             scenario,
				ConnectionId:         connectionID,
				InputsJson:           inputsJSON,
				SimulatedOutputsJson: outputsJSON,
			}))
			if err != nil {
				return fmt.Errorf("test workflow action fixture %s: %w", args[0], friendlyError(err))
			}
			return writeWorkflowFixtureResult(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the action")
	cmd.Flags().Int32Var(&version, "version", 0, "Pin a specific published version (0 evaluates active draft or latest)")
	cmd.Flags().BoolVar(&useDraft, "draft", false, "Require evaluating the active draft")
	cmd.Flags().StringVar(&scenario, "scenario", "valid_change", "Fixture scenario: valid_change, incompatible_binding, unavailable_connection, stale_target, lost_response")
	cmd.Flags().StringVar(&connectionID, "connection", "", "Override stubbed connection ID")
	cmd.Flags().StringVar(&inputsJSON, "inputs-json", "", "Optional JSON object overriding fixture inputs")
	cmd.Flags().StringVar(&outputsJSON, "outputs-json", "", "Optional JSON object overriding stubbed outputs")
	return cmd
}

func writeWorkflowActionList(w io.Writer, format string, resp *paprikav1.ListWorkflowActionsResponse) error {
	if format == outputJSON || format == outputYAML {
		return writeProtoOutput(w, format, resp)
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "ACTION ID\tTITLE\tEXECUTOR\tEFFECT\tPUBLISHED\tDRAFT"); err != nil {
		return fmt.Errorf("write header: %w", err)
	}
	for _, a := range resp.GetActions() {
		published := "-"
		if a.GetLatestPublishedVersion() > 0 {
			published = fmt.Sprintf("v%d", a.GetLatestPublishedVersion())
		}
		draft := "-"
		if a.GetHasDraft() {
			draft = fmt.Sprintf("Draft v%d", a.GetDraftVersion())
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			a.GetActionId(), a.GetTitle(), a.GetExecutor(), a.GetEffectType(), published, draft); err != nil {
			return fmt.Errorf("write action row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush action table: %w", err)
	}
	if _, err := fmt.Fprintln(w); err != nil {
		return fmt.Errorf("write newline: %w", err)
	}
	return writeAdapterDiscoveryTable(w, resp.GetAdapters())
}

func writeAdapterDiscoveryTable(w io.Writer, adapters []*paprikav1.WorkflowActionAdapter) error {
	if _, err := fmt.Fprintln(w, "ADAPTER CAPABILITY DISCOVERY:"); err != nil {
		return fmt.Errorf("write adapter title: %w", err)
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "ADAPTER\tSTATUS\tDETAILS"); err != nil {
		return fmt.Errorf("write adapter header: %w", err)
	}
	for _, a := range adapters {
		detail := a.GetSummary()
		if a.GetStatus() != "supported" && a.GetUnavailableReason() != "" {
			detail = a.GetUnavailableReason()
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\n", a.GetKind(), strings.ToUpper(a.GetStatus()), detail); err != nil {
			return fmt.Errorf("write adapter row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush adapter table: %w", err)
	}
	return nil
}

func writeWorkflowActionDetail(w io.Writer, format string, resp *paprikav1.GetWorkflowActionResponse) error {
	if format == outputJSON || format == outputYAML {
		return writeProtoOutput(w, format, resp)
	}
	action := resp.GetAction()
	spec := activeActionSpec(action)
	if _, err := fmt.Fprintf(w, "Action: %s (%s)\nRevision: %s · Published versions: %d\n",
		action.GetActionId(), spec.GetTitle(), action.GetRevision(), len(action.GetPublishedVersions())); err != nil {
		return fmt.Errorf("write action summary: %w", err)
	}
	if action.GetDraft() != nil {
		if _, err := fmt.Fprintf(w, "Active draft: Draft v%d (based on v%d, valid_for_publish=%v)\n",
			action.GetDraft().GetDraftVersion(), action.GetDraft().GetBasedOnVersion(), action.GetDraft().GetValidForPublish()); err != nil {
			return fmt.Errorf("write draft status: %w", err)
		}
	}
	if spec == nil {
		return nil
	}
	caps := spec.GetCapabilities()
	if _, err := fmt.Fprintf(w, "Executor: %s (%s)\nEffect: %s (%s)\nCapabilities: timeout=%ds maxAttempts=%d retry=%s reconcile=%s verify=%s cancel=%s async=%s\n",
		spec.GetExecutor(), spec.GetImplementationIdentity(), spec.GetEffectType(), spec.GetEffectSummary(),
		caps.GetTimeoutSeconds(), caps.GetMaxAttempts(), caps.GetRetryClassification(), caps.GetReconciliation(),
		caps.GetVerification(), caps.GetCancellation(), caps.GetAsyncCompletion()); err != nil {
		return fmt.Errorf("write action detail: %w", err)
	}
	return nil
}

func activeActionSpec(action *paprikav1.WorkflowActionDetail) *paprikav1.WorkflowActionContractSpec {
	if action == nil {
		return nil
	}
	if action.GetDraft() != nil && action.GetDraft().GetSpec() != nil {
		return action.GetDraft().GetSpec()
	}
	vers := action.GetPublishedVersions()
	if len(vers) == 0 {
		return nil
	}
	return vers[len(vers)-1].GetSpec()
}

func writeDraftSaveSummary(w io.Writer, resp *paprikav1.SaveWorkflowActionDraftResponse) error {
	d := resp.GetAction().GetDraft()
	if _, err := fmt.Fprintf(w, "Saved %s Draft v%d (based on v%d, revision=%s, valid_for_publish=%v)\n",
		resp.GetAction().GetActionId(), d.GetDraftVersion(), d.GetBasedOnVersion(), resp.GetAction().GetRevision(), resp.GetValidForPublish()); err != nil {
		return fmt.Errorf("write draft save summary: %w", err)
	}
	for _, issue := range resp.GetValidationIssues() {
		if _, err := fmt.Fprintf(w, "  [%s] %s (%s): %s\n", strings.ToUpper(issue.GetSeverity()), issue.GetCode(), issue.GetField(), issue.GetMessage()); err != nil {
			return fmt.Errorf("write draft issue: %w", err)
		}
	}
	return nil
}

func writeWorkflowFixtureResult(w io.Writer, format string, resp *paprikav1.TestWorkflowActionFixtureResponse) error {
	if format == outputJSON || format == outputYAML {
		return writeProtoOutput(w, format, resp)
	}
	r := resp.GetResult()
	if _, err := fmt.Fprintf(w, "Fixture test: %s [%s] · scenario=%s · outcome=%s\n%s\nSummary: %s\n",
		resp.GetActionId(), resp.GetEvaluatedTargetLabel(), r.GetScenario(), r.GetOutcome(), r.GetSafetyNotice(), r.GetSummary()); err != nil {
		return fmt.Errorf("write fixture header: %w", err)
	}
	for _, st := range r.GetSteps() {
		if _, err := fmt.Fprintf(w, "  - [%s] %s: %s\n", strings.ToUpper(st.GetStatus()), st.GetName(), st.GetDetail()); err != nil {
			return fmt.Errorf("write fixture step: %w", err)
		}
	}
	return nil
}

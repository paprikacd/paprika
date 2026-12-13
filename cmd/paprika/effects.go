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

func newEffectsCmd(
	ctx context.Context,
	clientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	ec := &effectsCLI{ctx: ctx, clientFn: clientFn, nsFn: nsFn, output: output}
	cmd := &cobra.Command{
		Use:     "effects",
		Aliases: []string{"effect"},
		Short:   "Inspect target-bound action intents, reconcile uncertain effects, and evaluate safety scenarios",
	}
	cmd.AddCommand(
		ec.listCmd(),
		ec.getCmd(),
		ec.reconcileCmd(),
		ec.verifyCmd(),
		ec.evalScenarioCmd(),
	)
	return cmd
}

type effectsCLI struct {
	ctx      context.Context
	clientFn func() (workflowsv1connect.WorkflowPlatformServiceClient, error)
	nsFn     func() string
	output   *string
}

func (e *effectsCLI) listCmd() *cobra.Command {
	var project, runID, phase string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List persisted target-bound effect invocations",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := e.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.ListEffectInvocations(e.ctx, connect.NewRequest(&workflowsv1.ListEffectInvocationsRequest{
				Namespace: e.nsFn(), Project: project, RunId: runID, Phase: phase,
			}))
			if err != nil {
				return fmt.Errorf("list effect invocations: %w", friendlyError(err))
			}
			return writeEffectList(cmd.OutOrStdout(), *e.output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Filter invocations to one Paprika project")
	cmd.Flags().StringVar(&runID, "run-id", "", "Filter invocations to one durable workflow run")
	cmd.Flags().StringVar(&phase, "phase", "", "Filter invocations by phase (outcome_unknown, reconciling, action_completed, conflict_stale_target)")
	return cmd
}

func (e *effectsCLI) getCmd() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get INVOCATION_ID",
		Short: "Inspect target binding, operation key, attempts, receipts, attribution, verification, and recovery",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := e.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.GetEffectInvocation(e.ctx, connect.NewRequest(&workflowsv1.GetEffectInvocationRequest{
				Namespace: e.nsFn(), Project: project, InvocationId: args[0],
			}))
			if err != nil {
				return fmt.Errorf("get effect invocation %s: %w", args[0], friendlyError(err))
			}
			return writeEffectDetail(cmd.OutOrStdout(), *e.output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the invocation")
	return cmd
}

func (e *effectsCLI) reconcileCmd() *cobra.Command {
	var project, receiptID, receiptOpKey, targetRev, targetOpKey, note string
	var receiptFound, confirmedNotApplied, targetDesired bool
	cmd := &cobra.Command{
		Use:   "reconcile INVOCATION_ID",
		Short: "Reconcile an uncertain effect using provider receipts and live target observation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := e.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.ReconcileEffectInvocation(e.ctx, connect.NewRequest(&workflowsv1.ReconcileEffectInvocationRequest{
				Namespace:                   e.nsFn(),
				Project:                     project,
				InvocationId:                args[0],
				ProviderReceiptFound:        receiptFound,
				ProviderReceiptId:           receiptID,
				ProviderReceiptOperationKey: receiptOpKey,
				ProviderConfirmedNotApplied: confirmedNotApplied,
				TargetAtDesiredValue:        targetDesired,
				TargetObservedRevision:      targetRev,
				TargetOperationKeyMarker:    targetOpKey,
				AdapterNote:                 note,
			}))
			if err != nil {
				return fmt.Errorf("reconcile effect invocation %s: %w", args[0], friendlyError(err))
			}
			if *e.output != "" && *e.output != "table" {
				return writeProtoOutput(cmd.OutOrStdout(), *e.output, res.Msg)
			}
			d := res.Msg.GetDecision()
			_, werr := fmt.Fprintf(cmd.OutOrStdout(), "Reconciled %s: attribution=%s phase=%s safe_to_retry=%t\n%s\n",
				args[0], d.GetAttribution(), d.GetResultingPhase(), d.GetSafeToTransportRetry(), d.GetSummary())
			if werr != nil {
				return fmt.Errorf("write reconcile output: %w", werr)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project")
	cmd.Flags().BoolVar(&receiptFound, "receipt-found", false, "Whether provider returned a matching receipt")
	cmd.Flags().StringVar(&receiptID, "receipt-id", "", "Provider receipt ID")
	cmd.Flags().StringVar(&receiptOpKey, "receipt-op-key", "", "Operation key recorded on the provider receipt")
	cmd.Flags().BoolVar(&confirmedNotApplied, "confirmed-not-applied", false, "Provider confirmed the operation key never ran")
	cmd.Flags().BoolVar(&targetDesired, "target-at-desired", false, "Live target matches desired state")
	cmd.Flags().StringVar(&targetRev, "target-rev", "", "Observed target resource revision")
	cmd.Flags().StringVar(&targetOpKey, "target-op-key", "", "Operation key marker observed on target")
	cmd.Flags().StringVar(&note, "note", "", "Adapter reconciliation note")
	return cmd
}

func (e *effectsCLI) verifyCmd() *cobra.Command {
	var project, verifyState, verifyNote, recoveryState, recoveryNote string
	cmd := &cobra.Command{
		Use:   "verify INVOCATION_ID",
		Short: "Record post-change verification and incident recovery separately from action completion",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := e.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.RecordEffectVerification(e.ctx, connect.NewRequest(&workflowsv1.RecordEffectVerificationRequest{
				Namespace:              e.nsFn(),
				Project:                project,
				InvocationId:           args[0],
				PostChangeVerification: verifyState,
				VerificationSummary:    verifyNote,
				RecoveryOutcome:        recoveryState,
				RecoverySummary:        recoveryNote,
			}))
			if err != nil {
				return fmt.Errorf("record effect verification %s: %w", args[0], friendlyError(err))
			}
			if *e.output != "" && *e.output != "table" {
				return writeProtoOutput(cmd.OutOrStdout(), *e.output, res.Msg)
			}
			inv := res.Msg.GetInvocation()
			_, werr := fmt.Fprintf(cmd.OutOrStdout(), "Updated %s: completion=%s verification=%s recovery=%s\n",
				inv.GetInvocationId(), inv.GetActionCompletion(), inv.GetPostChangeVerification(), inv.GetRecoveryOutcome())
			if werr != nil {
				return fmt.Errorf("write verification output: %w", werr)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project")
	cmd.Flags().StringVar(&verifyState, "verification", "passed", "Post-change verification state (passed|failed|inconclusive)")
	cmd.Flags().StringVar(&verifyNote, "verification-note", "", "Verification evidence summary")
	cmd.Flags().StringVar(&recoveryState, "recovery", "inconclusive", "Incident recovery outcome (recovered|not_recovered|inconclusive)")
	cmd.Flags().StringVar(&recoveryNote, "recovery-note", "", "Recovery evidence summary")
	return cmd
}

func (e *effectsCLI) evalScenarioCmd() *cobra.Command {
	var project, scenario string
	cmd := &cobra.Command{
		Use:   "eval-scenario",
		Short: "Run a deterministic #267 effect safety scenario without touching live clusters",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := e.clientFn()
			if err != nil {
				return fmt.Errorf("create workflow client: %w", err)
			}
			res, err := client.EvaluateEffectSafetyScenario(e.ctx, connect.NewRequest(&workflowsv1.EvaluateEffectSafetyScenarioRequest{
				Namespace: e.nsFn(), Project: project, Scenario: scenario,
			}))
			if err != nil {
				return fmt.Errorf("evaluate effect safety scenario: %w", friendlyError(err))
			}
			if *e.output != "" && *e.output != "table" {
				return writeProtoOutput(cmd.OutOrStdout(), *e.output, res.Msg)
			}
			_, werr := fmt.Fprintf(cmd.OutOrStdout(), "Scenario %s: passed=%t namespace_isolated=%t\n%s\n",
				res.Msg.GetScenario(), res.Msg.GetPassedInvariants(), res.Msg.GetNamespaceIsolated(), res.Msg.GetSummary())
			if werr != nil {
				return fmt.Errorf("write scenario output: %w", werr)
			}
			for _, a := range res.Msg.GetAssertions() {
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  ✓ %s\n", a); err != nil {
					return fmt.Errorf("write scenario assertion: %w", err)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project")
	cmd.Flags().StringVar(&scenario, "scenario", "crash_after_mutation_before_persistence",
		"Scenario (crash_after_mutation_before_persistence|desired_state_without_attribution|stale_review_after_wait|concurrent_target_change|cancel_with_active_external_effect)")
	return cmd
}

func writeEffectList(out io.Writer, format string, res *workflowsv1.ListEffectInvocationsResponse) error {
	if format != "" && format != "table" {
		return writeProtoOutput(out, format, res)
	}
	if len(res.GetInvocations()) == 0 {
		if _, err := fmt.Fprintln(out, "No effect invocations found."); err != nil {
			return fmt.Errorf("write empty effect list: %w", err)
		}
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "INVOCATION\tACTION\tOPKEY\tPHASE\tATTRIBUTION\tVERIFY\tRECOVERY"); err != nil {
		return fmt.Errorf("write effect header: %w", err)
	}
	for _, inv := range res.GetInvocations() {
		if _, err := fmt.Fprintf(tw, "%s\t%s@v%d\t%s\t%s\t%s\t%s\t%s\n",
			inv.GetInvocationId(), inv.GetActionId(), inv.GetActionVersion(), inv.GetOperationKey(),
			inv.GetPhase(), inv.GetAttribution(), inv.GetPostChangeVerification(), inv.GetRecoveryOutcome()); err != nil {
			return fmt.Errorf("write effect row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush effect table: %w", err)
	}
	return nil
}

func writeEffectDetail(out io.Writer, format string, res *workflowsv1.GetEffectInvocationResponse) error {
	if format != "" && format != "table" {
		return writeProtoOutput(out, format, res)
	}
	inv := res.GetInvocation()
	b := inv.GetBinding()
	if _, err := fmt.Fprintf(out, "Invocation: %s  OpKey: %s  Phase: %s\nTarget: %s/%s %s/%s (rev=%s, plan=%s)\nJobExecNS: %s  Attribution: %s\nCompletion: %s  Verification: %s  Recovery: %s\n",
		inv.GetInvocationId(), inv.GetOperationKey(), inv.GetPhase(),
		b.GetTargetCluster(), b.GetTargetNamespace(), b.GetTargetKind(), b.GetTargetName(), b.GetResourceRevision(), b.GetPlanHash(),
		b.GetJobExecutionNamespace(), inv.GetAttribution(),
		inv.GetActionCompletion(), inv.GetPostChangeVerification(), inv.GetRecoveryOutcome()); err != nil {
		return fmt.Errorf("write effect detail: %w", err)
	}
	return nil
}
